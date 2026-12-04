package archive

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	stagingExtractPrefix = ".extract-"
	stagingBackupPrefix  = ".archive-backup-"
	stagingMarkerSuffix  = ".marker"
)

// stagingMarkersInUse 记录本进程内当前持有租约的标记文件。flock/LockFileEx
// 本身能识别同进程的其他文件描述符，POSIX fcntl 记录锁在同进程内不会互相
// 冲突，因此统一用该表补齐进程内检测。
var stagingMarkersInUse sync.Map // map[string]struct{}

// stagingRegistryMu 序列化登记与探测。POSIX 记录锁是进程级的：打开并关闭
// 同一文件的任意描述符都会释放本进程在该文件上的全部锁。因此扫描/清理在
// 打开标记前必须先查登记表，命中时绝不 open/close；该互斥锁保证“查表→
// 打开→登记”之间不会与并发的 createStagingMarker 交错。
var stagingRegistryMu sync.Mutex

// 租约参数用于没有文件锁的平台（plan9、js/wasm 等）：解压期间按心跳间隔
// 重写标记内容以刷新 mtime，清理流程只删除 mtime 静默超过宽限期的目录。
// 宽限期必须显著大于心跳间隔。调用方可用 WithStagingLeaseHeartbeat 调整
// 心跳间隔，用 CleanupStagingWithGrace 调整清理宽限期；跨主机共享文件系统
// 时 mtime 依赖服务器时钟，两端应使用同一时间源。
const (
	// DefaultStagingLeaseHeartbeat 是没有文件锁平台上的默认心跳间隔。
	DefaultStagingLeaseHeartbeat = 2 * time.Second
	// DefaultStagingLeaseGrace 是没有文件锁平台上的默认清理宽限期。
	DefaultStagingLeaseGrace = 15 * time.Second
)

// stagingLockSupported 在编译期由各平台文件确定；声明为变量便于测试在
// 支持锁的平台上显式走租约分支。生产代码从不修改它。
var stagingLockSupported = platformStagingLockSupported

// stagingNow 便于测试推进“当前时间”。
var stagingNow = time.Now

// errStagingLockUnavailable 表示当前文件系统不提供 flock 能力。解压可以
// 降级为无锁继续，但清理流程无法判断目录是否正被使用，必须拒绝自动删除。
var errStagingLockUnavailable = errors.New("archive: staging lock unavailable")

// StagingKind 表示暂存目录的来源。
type StagingKind string

const (
	// StagingExtract 是解压过程中使用的临时目录。
	StagingExtract StagingKind = "extract"
	// StagingBackup 是合并提交前保存旧目标目录的备份。
	StagingBackup StagingKind = "backup"
)

// StagingDir 描述一个遗留的暂存目录及其处置建议。
type StagingDir struct {
	// Path 是暂存目录的绝对或相对路径（与传入的 parent 一致）。
	Path string
	// Kind 表示目录来自解压暂存还是提交备份。
	Kind StagingKind
	// SafeToDelete 表示删除该目录不会丢失用户数据。
	SafeToDelete bool
	// Reason 说明 SafeToDelete 的判断依据。
	Reason string
}

// stagingMarkerPath 返回暂存目录旁边的标记文件路径。标记与目录平级而不是
// 放在目录内部，避免被当作解压内容合并进目标目录。
func stagingMarkerPath(dir string) string { return dir + stagingMarkerSuffix }

func stagingKindOf(name string) (StagingKind, bool) {
	switch {
	case strings.HasPrefix(name, stagingExtractPrefix):
		return StagingExtract, true
	case strings.HasPrefix(name, stagingBackupPrefix):
		return StagingBackup, true
	default:
		return "", false
	}
}

func stagingMarkerContent(kind StagingKind) string {
	return "archive-staging v1 kind=" + string(kind) + "\n"
}

// writeStagingMarker 在 dir 旁写入标记文件，声明该目录由本包创建。
// 标记用 O_NOFOLLOW|O_EXCL 创建，避免跟随攻击者在可写父目录中预置的
// 符号链接或覆盖已有标记。
func writeStagingMarker(dir string, kind StagingKind) error {
	marker := stagingMarkerPath(dir)
	f, err := openFileNoFollow(marker, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("archive: write staging marker for %q: %w", dir, err)
	}
	_, writeErr := io.WriteString(f, stagingMarkerContent(kind))
	closeErr := f.Close()
	if writeErr != nil {
		return fmt.Errorf("archive: write staging marker for %q: %w", dir, writeErr)
	}
	if closeErr != nil {
		return fmt.Errorf("archive: write staging marker for %q: %w", dir, closeErr)
	}
	return nil
}

// createStagingMarker 创建标记并立即持有其排他锁，返回释放锁的函数。
// 心跳间隔使用 DefaultStagingLeaseHeartbeat。
func createStagingMarker(dir string, kind StagingKind) (release func(), err error) {
	return createStagingMarkerWithHeartbeat(dir, kind, DefaultStagingLeaseHeartbeat)
}

// createStagingMarkerWithHeartbeat 与 createStagingMarker 相同，但允许指定
// 无文件锁平台上的租约心跳间隔（<=0 时使用 DefaultStagingLeaseHeartbeat）。
//
// 先以 O_EXCL 创建空标记、加锁成功（文件系统不支持锁时明确降级）后才写入
// 内容，因此 CleanupStaging 在内容写全之前不会把该目录识别为暂存目录；内容
// 写全后锁已经在手，清理流程会跳过它。这消除了“写入标记”和“取得租约”
// 之间的删除窗口。
func createStagingMarkerWithHeartbeat(dir string, kind StagingKind, heartbeat time.Duration) (release func(), err error) {
	if heartbeat <= 0 {
		heartbeat = DefaultStagingLeaseHeartbeat
	}
	stagingRegistryMu.Lock()
	defer stagingRegistryMu.Unlock()
	f, err := openFileNoFollow(stagingMarkerPath(dir), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("archive: write staging marker for %q: %w", dir, err)
	}
	acquired, lockErr := lockStagingFile(f)
	switch {
	case errors.Is(lockErr, errStagingLockUnavailable):
		// 文件系统不支持锁定：解压仍需可用，降级为无锁；CleanupStaging
		// 会因无法判定使用状态而拒绝删除该目录（锁能力存在的平台）。
	case lockErr != nil:
		_ = f.Close()
		return nil, fmt.Errorf("archive: lock staging marker for %q: %w", dir, lockErr)
	case !acquired:
		_ = f.Close()
		return nil, fmt.Errorf("archive: staging marker for %q is in use", dir)
	}
	content := []byte(stagingMarkerContent(kind))
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("archive: write staging marker for %q: %w", dir, err)
	}
	var stopLease func()
	if !stagingLockSupported {
		stopLease = startStagingLease(f, content, heartbeat)
	}
	marker := stagingMarkerPath(dir)
	stagingMarkersInUse.Store(marker, struct{}{})
	return func() {
		if stopLease != nil {
			stopLease()
		}
		_ = f.Close()
		stagingMarkersInUse.Delete(marker)
	}, nil
}

// startStagingLease 在无文件锁平台上定期重写标记内容，使 mtime 保持新鲜。
// 清理流程据此判断暂存目录是否仍被使用；返回的函数停掉后台刷新。interval
// 是每次刷新的间隔，<=0 时使用 DefaultStagingLeaseHeartbeat。
func startStagingLease(f *os.File, content []byte, interval time.Duration) func() {
	if interval <= 0 {
		interval = DefaultStagingLeaseHeartbeat
	}
	stop := make(chan struct{})
	var once sync.Once
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				// 用 Seek+Write 而不是 WriteAt：plan9 的 os.File.WriteAt
				// 依赖 pread，可能不可用。内容长度不变，文件大小保持稳定。
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					return
				}
				if _, err := f.Write(content); err != nil {
					return
				}
			}
		}
	}()
	// 停止时等待后台 goroutine 退出：调用方随后会关闭标记文件，不能让刷新
	// 与 Close 并发写同一个描述符。
	return func() { once.Do(func() { close(stop); <-done }) }
}

// lockStagingMarker 以非阻塞方式尝试独占标记文件。busy 表示同一暂存目录
// 正被活动的压缩/解压流程持有；busy 为 false 时返回的 release 持有锁。
// 文件系统不提供锁能力时返回 ErrStagingCleanupUnsupported，调用方应拒绝
// 自动删除该目录。
func lockStagingMarker(marker string) (busy bool, release func(), err error) {
	stagingRegistryMu.Lock()
	defer stagingRegistryMu.Unlock()
	// POSIX 记录锁同进程不冲突，且 open/close 会释放进程级锁；已登记的
	// 标记直接判定为使用中，禁止打开。
	if _, ok := stagingMarkersInUse.Load(marker); ok {
		return true, nil, nil
	}
	// 以 O_RDWR 打开：Solaris/AIX 的记录锁实现（staging_lock_fcntl.go）用
	// F_WRLCK，而 POSIX 要求 F_WRLCK 的 fd 可写，O_RDONLY 会直接 EBADF。
	f, err := openFileNoFollow(marker, os.O_RDWR, 0)
	if err != nil {
		return false, nil, err
	}
	acquired, err := lockStagingFile(f)
	if err != nil {
		_ = f.Close()
		if errors.Is(err, errStagingLockUnavailable) {
			return false, nil, fmt.Errorf("%w: cannot verify whether %q is in use; use CleanupStagingUnsafe to force cleanup", ErrStagingCleanupUnsupported, marker)
		}
		return false, nil, err
	}
	if !acquired {
		_ = f.Close()
		return true, nil, nil
	}
	stagingMarkersInUse.Store(marker, struct{}{})
	return false, func() {
		_ = f.Close()
		stagingMarkersInUse.Delete(marker)
	}, nil
}

// removeStagingMarker 删除标记文件；文件不存在视为成功。
func removeStagingMarker(dir string) error {
	if err := os.Remove(stagingMarkerPath(dir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("archive: remove staging marker for %q: %w", dir, err)
	}
	return nil
}

// hasStagingMarker 报告 dir 旁是否存在内容匹配 kind 的普通文件标记。
// 符号链接、大小不符、内容不符或缺失都视为不是本包创建的目录。本进程正
// 持有租约的标记直接视为有效，不打开文件（避免 POSIX 记录锁被 close 释放）。
//
// 标记通过 O_NOFOLLOW 打开，并在同一个文件描述符上校验类型与大小，避免
// “先 Lstat 再 ReadFile”之间被替换成超大文件或符号链接。
func hasStagingMarker(dir string, kind StagingKind) bool {
	marker := stagingMarkerPath(dir)
	stagingRegistryMu.Lock()
	defer stagingRegistryMu.Unlock()
	// 本进程正在使用的标记绝不打开：POSIX 记录锁会因 close 被释放。
	if _, ok := stagingMarkersInUse.Load(marker); ok {
		return true
	}
	// 先做一次快速类型检查，避免把 FIFO/设备文件当普通文件打开而阻塞。
	if info, err := os.Lstat(marker); err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := openFileNoFollow(marker, os.O_RDONLY, 0)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	expected := stagingMarkerContent(kind)
	if info.Size() != int64(len(expected)) {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(expected))+1))
	if err != nil || len(data) != len(expected) {
		return false
	}
	return string(data) == expected
}

// StagingDirs 返回 parent 目录中由本包遗留的暂存目录及其处置建议。
// 只有带标记文件（由本包在创建暂存目录时写入）的目录才会被返回，用户
// 自行创建的 .extract-* 或 .archive-backup-* 目录不会被误判。
//
// 解压暂存目录只包含失败/中断的解压产物，可安全删除；提交备份目录可能
// 保存着目标目录的唯一旧副本，SafeToDelete 为 false，删除前应人工确认。
// SafeToDelete 只表示删除不会丢失用户数据，并不表示目录当前未被使用：
// 活动解压目录同样是 true，直接删除可能破坏正在进行的解压，清理请使用
// CleanupStaging（它会跳过使用中的目录）。函数只读取目录，不修改文件系统。
func StagingDirs(parent string) ([]StagingDir, error) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil, fmt.Errorf("archive: read staging parent %q: %w", parent, err)
	}
	var dirs []StagingDir
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		kind, ok := stagingKindOf(entry.Name())
		if !ok {
			continue
		}
		dir := filepath.Join(parent, entry.Name())
		if !hasStagingMarker(dir, kind) {
			continue
		}
		info := StagingDir{Path: dir, Kind: kind}
		if kind == StagingExtract {
			info.SafeToDelete = true
			info.Reason = "解压过程中留下的部分产物，不含用户数据；若目录仍在使用，请通过 CleanupStaging 清理，不要直接删除"
		} else {
			info.SafeToDelete = false
			info.Reason = "可能保存目标目录的唯一旧副本，删除前请人工确认并备份"
		}
		dirs = append(dirs, info)
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Path < dirs[j].Path })
	return dirs, nil
}

// CleanupStaging 删除 parent 目录中判定为可安全删除的暂存目录，并清理孤儿
// 标记文件（没有对应目录，或原路径已被符号链接/普通文件取代），返回删除的
// 目录与标记数量（同一暂存单元只计一次）。SafeToDelete 为 false 的备份
// 目录会被保留，调用方可先通过 StagingDirs 检查再决定是否手工处理。孤儿
// 标记同样遵守 mtime 宽限期（无文件锁平台使用 grace，有文件锁的平台使用
// DefaultStagingLeaseGrace），避免误删并发提交流程预留的标记文件。
//
// 在支持文件锁的平台上，正在被压缩/解压使用的暂存目录会被跳过。没有文件
// 锁的平台（plan9、js/wasm 等）使用 mtime 租约：只删除标记静默超过
// DefaultStagingLeaseGrace 的目录，可用 CleanupStagingWithGrace 自定义
// 宽限期。锁能力存在但文件系统拒绝加锁（如部分 NFS/FUSE）时返回
// ErrStagingCleanupUnsupported 并拒绝删除，避免误删并发解压目录。
//
// 清理是尽力而为的：单个目录删除失败不会阻止后续目录处理，所有错误会合并
// 返回；出错后可以幂等重试。确认不存在并发压缩/解压进程时，可改用
// CleanupStagingUnsafe。
func CleanupStaging(parent string) (removed int, err error) {
	return cleanupStaging(parent, stagingLockSupported, false, DefaultStagingLeaseGrace)
}

// CleanupStagingWithGrace 与 CleanupStaging 相同，但在没有文件锁的平台上
// 使用 grace 作为 mtime 静默宽限期；grace <= 0 返回 ErrInvalidOption。
// 在支持文件锁的平台上 grace 用于孤儿标记的宽限期（目录清理依靠锁）。
func CleanupStagingWithGrace(parent string, grace time.Duration) (removed int, err error) {
	if grace <= 0 {
		return 0, fmt.Errorf("%w: staging lease grace must be positive, got %v", ErrInvalidOption, grace)
	}
	return cleanupStaging(parent, stagingLockSupported, false, grace)
}

// CleanupStagingUnsafe 与 CleanupStaging 类似，但跳过“目录是否正被使用”
// 的检查（包括租约宽限期），也不要求在支持文件锁的平台上运行。
//
// 该函数会删除判定为 SafeToDelete 的暂存目录，即使此时仍有压缩/解压流程在
// 使用它，因此只应在确认没有并发操作时使用；典型场景是没有文件锁的平台
// 上清理遗留目录，或文件系统不提供锁能力时手工恢复。备份目录仍然保留。
func CleanupStagingUnsafe(parent string) (removed int, err error) {
	return cleanupStaging(parent, true, true, 0)
}

func cleanupStaging(parent string, lockSupported, unsafe bool, grace time.Duration) (removed int, err error) {
	if !lockSupported && !unsafe {
		return cleanupStagingByLease(parent, grace)
	}
	dirs, err := StagingDirs(parent)
	if err != nil {
		return 0, err
	}
	var errs []error
	// countedMarkers 记录已经按目录计入 removed 的标记，避免目录删除成功、
	// 标记删除失败后又被孤儿扫描重复计数。
	countedMarkers := make(map[string]struct{}, len(dirs))
	for _, dir := range dirs {
		if !dir.SafeToDelete {
			continue
		}
		removedDir, cleanupErr := cleanupStagingDir(dir.Path, unsafe)
		if cleanupErr != nil {
			errs = append(errs, cleanupErr)
		}
		if removedDir {
			removed++
			countedMarkers[stagingMarkerPath(dir.Path)] = struct{}{}
		}
	}
	orphans, err := orphanStagingMarkers(parent, grace)
	if err != nil {
		errs = append(errs, err)
	}
	for _, marker := range orphans {
		_, counted := countedMarkers[marker]
		if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("archive: remove orphan staging marker %q: %w", marker, err))
			continue
		}
		if !counted {
			removed++
		}
	}
	return removed, errors.Join(errs...)
}

// cleanupStagingByLease 是无可信文件锁平台上的清理路径：只删除标记 mtime
// 静默超过 grace 的暂存目录，避免删除仍在心跳的活动解压目录。跨主机共享
// 文件系统时依赖服务器端 mtime，grace 应显著大于最大心跳间隔。
func cleanupStagingByLease(parent string, grace time.Duration) (removed int, err error) {
	if grace <= 0 {
		grace = DefaultStagingLeaseGrace
	}
	dirs, err := StagingDirs(parent)
	if err != nil {
		return 0, err
	}
	var errs []error
	countedMarkers := make(map[string]struct{}, len(dirs))
	for _, dir := range dirs {
		if !dir.SafeToDelete {
			continue
		}
		marker := stagingMarkerPath(dir.Path)
		info, statErr := os.Lstat(marker)
		if statErr != nil {
			if !errors.Is(statErr, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("archive: stat staging marker %q: %w", marker, statErr))
			}
			continue
		}
		if stagingNow().Sub(info.ModTime()) < grace {
			continue
		}
		if rmErr := os.RemoveAll(dir.Path); rmErr != nil {
			errs = append(errs, fmt.Errorf("archive: remove staging directory %q: %w", dir.Path, rmErr))
			continue
		}
		removed++
		countedMarkers[marker] = struct{}{}
		if rmErr := os.Remove(marker); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("archive: remove staging marker %q: %w", marker, rmErr))
		}
	}
	orphans, orphanErr := orphanStagingMarkers(parent, grace)
	if orphanErr != nil {
		errs = append(errs, orphanErr)
	}
	for _, marker := range orphans {
		if rmErr := os.Remove(marker); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("archive: remove orphan staging marker %q: %w", marker, rmErr))
			continue
		}
		if _, counted := countedMarkers[marker]; !counted {
			removed++
		}
	}
	return removed, errors.Join(errs...)
}

// cleanupStagingDir 尝试持锁并删除一个可安全删除的暂存目录。removed 表示
// 目录已被删除；目录正被活动的压缩/解压流程使用时返回 (false, nil)，交给
// 下一次清理。unsafe 为 true 时跳过持锁与占用检查。
func cleanupStagingDir(dir string, unsafe bool) (removed bool, err error) {
	if !unsafe {
		busy, release, err := lockStagingMarker(stagingMarkerPath(dir))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// 标记已被并发的清理流程删除，暂存单元正在收尾。
				return false, nil
			}
			return false, fmt.Errorf("archive: lock staging marker for %q: %w", dir, err)
		}
		if busy {
			return false, nil
		}
		defer release()
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, fmt.Errorf("archive: remove staging dir %q: %w", dir, err)
	}
	if err := removeStagingMarker(dir); err != nil {
		return true, err
	}
	return true, nil
}

// orphanStagingMarkers 返回 parent 中没有对应暂存目录、但内容确实是本包
// 标记的标记文件路径，用于清理崩溃或标记删除失败留下的孤儿标记。
//
// grace > 0 时跳过修改时间在宽限期内的标记：提交流程会先写备份目录的标记
// 再把目标 rename 成备份目录，这中间存在"标记已存在、目录尚未出现"的短暂
// 窗口，立即清扫会把并发提交正在使用的标记误当孤儿删除。
func orphanStagingMarkers(parent string, grace time.Duration) ([]string, error) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil, fmt.Errorf("archive: read staging parent %q: %w", parent, err)
	}
	var markers []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, stagingMarkerSuffix) {
			continue
		}
		base := strings.TrimSuffix(name, stagingMarkerSuffix)
		kind, ok := stagingKindOf(base)
		if !ok {
			continue
		}
		// 目录不存在，或原路径已被符号链接/普通文件取代，都视为孤儿标记。
		dir := filepath.Join(parent, base)
		if info, statErr := os.Lstat(dir); statErr == nil && info.IsDir() {
			continue
		} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		if !hasStagingMarker(dir, kind) {
			continue
		}
		marker := filepath.Join(parent, name)
		if grace > 0 {
			info, statErr := os.Lstat(marker)
			if statErr != nil || stagingNow().Sub(info.ModTime()) < grace {
				continue
			}
		}
		markers = append(markers, marker)
	}
	sort.Strings(markers)
	return markers, nil
}
