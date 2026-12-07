package archive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestCommitDirConcurrentReplaceKeepsForeignTree 注入一个 rename：先真正把
// 新树 rename 到目标，再模拟另一个进程赢得同一个目标（删除并换成外来目录）。
// 回滚必须识别出目标已被替换，既不能删除也不能覆盖外来树，而是保留备份。
func TestCommitDirConcurrentReplaceKeepsForeignTree(t *testing.T) {
	base := t.TempDir()
	dst := filepath.Join(base, "out")
	tempRoot := filepath.Join(base, ".extract-new")
	mustWrite(t, filepath.Join(dst, "old.txt"), "old", 0o600)
	mustWrite(t, filepath.Join(tempRoot, "new.txt"), "new", 0o600)

	ops := defaultCommitFSOps
	ops.rename = func(oldpath, newpath string) error {
		if err := os.Rename(oldpath, newpath); err != nil {
			return err
		}
		if oldpath == tempRoot && newpath == dst {
			// 模拟并发解压：在本进程 rename 之后立刻替换目标目录。
			if err := os.RemoveAll(dst); err != nil {
				return err
			}
			if err := os.Mkdir(dst, 0o750); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dst, "foreign.txt"), []byte("foreign"), 0o600)
		}
		return nil
	}

	err := commitDirWith(tempRoot, dst, ops)
	if !errors.Is(err, ErrDestinationConflict) {
		t.Fatalf("err = %v, want ErrDestinationConflict", err)
	}
	if got := mustRead(t, filepath.Join(dst, "foreign.txt")); got != "foreign" {
		t.Fatalf("foreign tree was modified: %q", got)
	}
	assertNotExist(t, filepath.Join(dst, "new.txt"))

	backups := backupDirs(t, base)
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want exactly one retained backup", backups)
	}
	if got := mustRead(t, filepath.Join(backups[0], "old.txt")); got != "old" {
		t.Fatalf("backup contents = %q, want old content", got)
	}
	if !hasStagingMarker(backups[0], StagingBackup) {
		t.Fatal("retained backup must keep its StagingBackup marker")
	}
	if !strings.Contains(err.Error(), "preserved at") {
		t.Fatalf("error must name the retained backup path: %v", err)
	}
}

// TestUntarGzConcurrentSameDestination 并发解压到同一目标。进程内按目标
// 串行化提交，因此所有调用要么全部成功且最终树完整，要么返回错误，但不能
// 丢失任何一次成功提交的结果。
func TestUntarGzConcurrentSameDestination(t *testing.T) {
	archivePath := writeTempArchive(t, "same.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/", typ: tarTypeDir, mode: 0o750},
		{name: "top/a.txt", typ: tarTypeReg, mode: 0o600, body: "A"},
		{name: "top/b.txt", typ: tarTypeReg, mode: 0o600, body: "B"},
		{name: "top.txt", typ: tarTypeReg, mode: 0o600, body: "root"},
	}))
	dst := filepath.Join(t.TempDir(), "out")

	const goroutines = 8
	errs := make([]error, goroutines)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = UntarGz(archivePath, dst)
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: UntarGz: %v", i, err)
		}
	}
	if got := mustRead(t, filepath.Join(dst, "top", "a.txt")); got != "A" {
		t.Fatalf("top/a.txt = %q", got)
	}
	if got := mustRead(t, filepath.Join(dst, "top", "b.txt")); got != "B" {
		t.Fatalf("top/b.txt = %q", got)
	}
	if got := mustRead(t, filepath.Join(dst, "top.txt")); got != "root" {
		t.Fatalf("top.txt = %q", got)
	}
}

// TestResolveHardlinksLongChain 构造一条 2000 级的硬链接链（全部条目都
// 指向链上后一个尚未出现的链接），旧实现需要 O(N²) 次重扫；新实现应一次
// 解析完成。不检查耗时，只验证正确性。
func TestResolveHardlinksLongChain(t *testing.T) {
	const links = 2000
	items := make([]tarItem, 0, links+2)
	items = append(items, tarItem{name: "top/", typ: tarTypeDir, mode: 0o750})
	// 先放链头，再放目标：所有硬链接都会延后解析。
	for i := links - 1; i >= 1; i-- {
		items = append(items, tarItem{
			name: "top/f" + itoa(i),
			typ:  tarHardlink,
			link: "top/f" + itoa(i-1),
		})
	}
	items = append(items, tarItem{name: "top/f0", typ: tarTypeReg, mode: 0o600, body: "chain"})
	archivePath := writeTempArchive(t, "chain.tar.gz", buildTarGz(t, items))
	dst := filepath.Join(t.TempDir(), "out")
	if err := UntarGz(archivePath, dst); err != nil {
		t.Fatalf("UntarGz long chain: %v", err)
	}
	for _, name := range []string{"top/f0", "top/f1", "top/f" + itoa(links-1)} {
		if got := mustRead(t, filepath.Join(dst, name)); got != "chain" {
			t.Fatalf("%s = %q", name, got)
		}
	}
	first, err := os.Lstat(filepath.Join(dst, "top", "f0"))
	if err != nil {
		t.Fatal(err)
	}
	last, err := os.Lstat(filepath.Join(dst, "top", "f"+itoa(links-1)))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(first, last) {
		t.Fatal("hardlink chain was not materialized as the same inode")
	}
}

// TestHardlinkRejectsSymlinkParentOfOwnPath 硬链接自身的父路径经过符号链接
// 时，必须像普通文件条目一样拒绝，不能顺着符号链接写到解压根之外。
func TestHardlinkRejectsSymlinkParentOfOwnPath(t *testing.T) {
	requireSymlinkSupport(t)
	archivePath := writeTempArchive(t, "link-parent.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/", typ: tarTypeDir, mode: 0o750},
		{name: "top/d/", typ: tarTypeDir, mode: 0o750},
		{name: "top/f", typ: tarTypeReg, mode: 0o600, body: "data"},
		{name: "top/s", typ: tarSymlink, link: "d"},
		{name: "top/s/l", typ: tarHardlink, link: "top/f"},
	}))
	dst := filepath.Join(t.TempDir(), "out")
	err := UntarGz(archivePath, dst)
	if !errors.Is(err, ErrSymlinkEscapesRoot) {
		t.Fatalf("err = %v, want ErrSymlinkEscapesRoot", err)
	}
	assertNotExist(t, filepath.Join(dst, "top", "d", "l"))
}

// TestResolveHardlinksCycleRejected 环形硬链接链必须报告 ErrMissingHardlinkTarget，
// 而不是无限重试或栈溢出。
func TestResolveHardlinksCycleRejected(t *testing.T) {
	archivePath := writeTempArchive(t, "cycle.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/", typ: tarTypeDir, mode: 0o750},
		{name: "top/a", typ: tarHardlink, link: "top/b"},
		{name: "top/b", typ: tarHardlink, link: "top/a"},
	}))
	dst := filepath.Join(t.TempDir(), "out")
	err := UntarGz(archivePath, dst)
	if !errors.Is(err, ErrMissingHardlinkTarget) {
		t.Fatalf("err = %v, want ErrMissingHardlinkTarget", err)
	}
	if !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("error should describe the cycle: %v", err)
	}
}

// TestTarGzTrailingNonZeroRejected tar 结束标记之后允许零填充，但任何非零
// 字节都表示存在第二个数据流，必须拒绝。
func TestTarGzTrailingNonZeroRejected(t *testing.T) {
	zeroPadding := make([]byte, 4096)
	good := writeTempArchive(t, "zero-pad.tar.gz", tarGzWithTrailer(t, zeroPadding))
	dst := filepath.Join(t.TempDir(), "ok")
	if err := UntarGz(good, dst); err != nil {
		t.Fatalf("zero padding should be accepted: %v", err)
	}
	if got := mustRead(t, filepath.Join(dst, "top", "a.txt")); got != "x" {
		t.Fatalf("top/a.txt = %q", got)
	}

	badTrailer := make([]byte, 4096)
	badTrailer[1024] = 'X'
	bad := writeTempArchive(t, "bad-pad.tar.gz", tarGzWithTrailer(t, badTrailer))
	err := UntarGz(bad, filepath.Join(t.TempDir(), "bad"))
	if !errors.Is(err, ErrTrailingData) {
		t.Fatalf("err = %v, want ErrTrailingData", err)
	}
}

// tarGzWithTrailer 在第一个 gzip member 内、tar 结束标记之后追加给定字节。
func tarGzWithTrailer(t *testing.T, trailer []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte("x")
	header := &tar.Header{
		Name:     "top/a.txt",
		Typeflag: tar.TypeReg,
		Mode:     0o600,
		Size:     int64(len(body)),
		ModTime:  time.Unix(0, 0).UTC(),
	}
	if err := tw.WriteHeader(header); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatalf("write tar body: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if _, err := gz.Write(trailer); err != nil {
		t.Fatalf("write trailer: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

// itoa 避免在测试里为格式化整数引入额外依赖。
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for v > 0 {
		i--
		digits[i] = byte('0' + v%10)
		v /= 10
	}
	return string(digits[i:])
}
