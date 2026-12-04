package archive

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSizeInfo 让测试可以声明与真实内容不一致的大小，覆盖“源文件在扫描后
// 继续增长”时按实际读取字节兜底的配额检查。
type fakeSizeInfo struct {
	os.FileInfo
	size int64
}

func (f fakeSizeInfo) Size() int64 { return f.size }

func TestQuotaReaderLimits(t *testing.T) {
	var total int64
	q := &quotaReader{r: strings.NewReader("hello"), total: &total, maxFile: 3, maxTotal: 100}
	if _, err := q.Read(make([]byte, 8)); !errors.Is(err, ErrFileSizeExceeded) {
		t.Fatalf("single file limit error = %v, want ErrFileSizeExceeded", err)
	}

	total = 0
	q = &quotaReader{r: strings.NewReader("hello"), total: &total, maxTotal: 3}
	if _, err := q.Read(make([]byte, 8)); !errors.Is(err, ErrTotalSizeExceeded) {
		t.Fatalf("total limit error = %v, want ErrTotalSizeExceeded", err)
	}

	total = 0
	q = &quotaReader{r: strings.NewReader("hello"), total: &total}
	data, err := io.ReadAll(q)
	if err != nil || string(data) != "hello" || total != 5 {
		t.Fatalf("unlimited reader = %q, %v, total %d", data, err, total)
	}
}

func TestZipWriteEntryEnforcesActualSize(t *testing.T) {
	src := filepath.Join(t.TempDir(), "grow.bin")
	mustWrite(t, src, strings.Repeat("x", 256), 0o600)
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	entry := sourceEntry{
		abs:  src,
		name: "grow.bin",
		// 声明大小为 0：遍历阶段的 stat 预检会放行，实际读取时由配额兜底。
		info: fakeSizeInfo{FileInfo: info, size: 0},
		kind: kindRegular,
	}

	total := int64(0)
	opts := DefaultOptions()
	opts.MaxFileSize = 64
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err = writeZipEntry(zw, entry, make([]byte, 16), &total, opts)
	if !errors.Is(err, ErrFileSizeExceeded) {
		t.Fatalf("zip entry size error = %v, want ErrFileSizeExceeded", err)
	}
	_ = zw.Close()

	total = 0
	opts = DefaultOptions()
	opts.MaxFileSize = 0
	opts.MaxTotalSize = 100
	buf.Reset()
	zw = zip.NewWriter(&buf)
	err = writeZipEntry(zw, entry, make([]byte, 16), &total, opts)
	if !errors.Is(err, ErrTotalSizeExceeded) {
		t.Fatalf("zip total size error = %v, want ErrTotalSizeExceeded", err)
	}
	_ = zw.Close()
}

func TestZipDeclaredEntryCount(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.zip")

	// 普通 EOCD：3 个条目 + 5 字节注释。
	eocd := make([]byte, zipEOCDLen+5)
	binary.LittleEndian.PutUint32(eocd[0:], zipEOCDSignature)
	binary.LittleEndian.PutUint16(eocd[8:], 3)
	binary.LittleEndian.PutUint16(eocd[10:], 3)
	binary.LittleEndian.PutUint16(eocd[20:], 5)
	if err := os.WriteFile(path, eocd, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	count, known, err := zipDeclaredEntryCount(f, int64(len(eocd)))
	if err != nil || !known || count != 3 {
		t.Fatalf("plain EOCD count = %d, known %v, err %v", count, known, err)
	}
	_ = f.Close()

	// zip64：EOCD 的 total entries 是 0xFFFF，真实值在 zip64 EOCD 中。
	prefix := []byte("prefix-123")
	z64Offset := uint64(len(prefix))
	z64 := make([]byte, zip64EOCDLen)
	binary.LittleEndian.PutUint32(z64[0:], zip64EOCDSignature)
	binary.LittleEndian.PutUint64(z64[4:], zip64EOCDLen-12)
	binary.LittleEndian.PutUint64(z64[32:], 70000)
	locator := make([]byte, zip64LocatorLen)
	binary.LittleEndian.PutUint32(locator[0:], zip64LocatorSignature)
	binary.LittleEndian.PutUint64(locator[8:], z64Offset)
	eocd = make([]byte, zipEOCDLen)
	binary.LittleEndian.PutUint32(eocd[0:], zipEOCDSignature)
	binary.LittleEndian.PutUint16(eocd[6:], 0xFFFF)
	binary.LittleEndian.PutUint16(eocd[8:], 0xFFFF)
	binary.LittleEndian.PutUint16(eocd[10:], 0xFFFF)
	var archive bytes.Buffer
	archive.Write(prefix)
	archive.Write(z64)
	archive.Write(locator)
	archive.Write(eocd)
	if err := os.WriteFile(path, archive.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err = os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	count, known, err = zipDeclaredEntryCount(f, int64(archive.Len()))
	if err != nil || !known || count != 70000 {
		t.Fatalf("zip64 EOCD count = %d, known %v, err %v", count, known, err)
	}
	_ = f.Close()

	// 0xFFFF 但没有 zip64 记录：声明值不可靠，交由 archive/zip 兜底。
	eocd = make([]byte, zipEOCDLen)
	binary.LittleEndian.PutUint32(eocd[0:], zipEOCDSignature)
	binary.LittleEndian.PutUint16(eocd[6:], 0xFFFF)
	binary.LittleEndian.PutUint16(eocd[8:], 0xFFFF)
	binary.LittleEndian.PutUint16(eocd[10:], 0xFFFF)
	if err := os.WriteFile(path, eocd, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err = os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, known, err = zipDeclaredEntryCount(f, int64(len(eocd))); err != nil || known {
		t.Fatalf("unreliable EOCD known = %v, err %v", known, err)
	}
	_ = f.Close()

	// 没有 EOCD：明确拒绝，避免把任意二进制文件当成 zip。
	if err := os.WriteFile(path, make([]byte, 128), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err = os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = zipDeclaredEntryCount(f, 128); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("missing EOCD error = %v, want ErrUnsupportedFormat", err)
	}
	_ = f.Close()
}

func TestUnzipRejectsDeclaredEntryOverflow(t *testing.T) {
	archive := writeTempArchive(t, "many.zip", buildZip(t, []zipItem{
		{name: "a.txt", mode: 0o644, body: "a"},
		{name: "b.txt", mode: 0o644, body: "b"},
		{name: "c.txt", mode: 0o644, body: "c"},
	}))
	dst := filepath.Join(t.TempDir(), "out")
	err := Unzip(archive, dst, WithMaxFiles(2))
	if !errors.Is(err, ErrEntryCountExceeded) {
		t.Fatalf("Unzip() error = %v, want ErrEntryCountExceeded", err)
	}
	assertNotExist(t, dst)

	if err := Unzip(archive, dst, WithMaxFiles(3)); err != nil {
		t.Fatalf("Unzip() within limit: %v", err)
	}
}

func TestWithOptionsConcurrentReuse(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "hello", 0o600)
	opts := DefaultOptions()
	opts.AllowedExtensions = []string{"TXT"}
	option := WithOptions(opts)

	// 顺序复用时每次应用必须拿到独立的切片：否则后续修改会污染已经解析
	// 的选项，并发复用时还会触发数据竞争。
	var first, second ArchiveOptions
	option(&first)
	option(&second)
	first.AllowedExtensions[0] = ".mutated"
	if got := second.AllowedExtensions[0]; got != "TXT" {
		t.Fatalf("option applications share backing array: %q", got)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := Zip(src, filepath.Join(t.TempDir(), "out.zip"), option); err != nil {
				t.Errorf("concurrent Zip: %v", err)
			}
		}()
	}
	wg.Wait()
}

func TestStartStagingLeaseJoinsOnStop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marker")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("lease")
	if _, err := f.Write(content); err != nil {
		t.Fatal(err)
	}
	stop := startStagingLease(f, content, 5*time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	stop()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("marker mtime changed after stop: %v -> %v", before.ModTime(), after.ModTime())
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
