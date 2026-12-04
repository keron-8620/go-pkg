//go:build unix

package fileutils

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type randTree struct {
	r *rand.Rand
	t *testing.T
}

func (g *randTree) file(path string) {
	g.t.Helper()
	modes := []os.FileMode{0o644, 0o600, 0o755, 0o444}
	mode := modes[g.r.Intn(len(modes))]
	content := make([]byte, g.r.Intn(2048))
	for i := range content {
		content[i] = byte(g.r.Intn(256))
	}
	require.NoError(g.t, os.WriteFile(path, content, mode))
	require.NoError(g.t, os.Chmod(path, mode))
	mt := time.Unix(int64(1_500_000_000+g.r.Intn(20_000_000)), 0)
	require.NoError(g.t, os.Chtimes(path, mt, mt))
}

func (g *randTree) symlink(path string) {
	g.t.Helper()
	targets := []string{"missing-" + strconv.Itoa(g.r.Intn(10)), ".", "..", "self-" + strconv.Itoa(g.r.Intn(10))}
	require.NoError(g.t, os.Symlink(targets[g.r.Intn(len(targets))], path))
}

func (g *randTree) tree(dir string, depth int) {
	n := 1 + g.r.Intn(4)
	for i := 0; i < n; i++ {
		name := filepath.Join(dir, "e"+strconv.Itoa(i)+"_"+strconv.Itoa(g.r.Intn(100)))
		switch g.r.Intn(10) {
		case 0, 1, 2, 3, 4, 5, 6:
			g.file(name)
		case 7, 8:
			require.NoError(g.t, os.Mkdir(name, 0o755))
			if depth < 3 {
				g.tree(name, depth+1)
			}
		default:
			g.symlink(name)
		}
	}
}

func collectEntries(t *testing.T, root string) map[string]string {
	t.Helper()
	entries := map[string]string{}
	require.NoError(t, filepath.Walk(root, func(p string, _ os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		entries[rel] = p
		return nil
	}))
	return entries
}

func assertTreesEqual(t *testing.T, src, dst string) {
	t.Helper()
	srcEntries := collectEntries(t, src)
	dstEntries := collectEntries(t, dst)
	require.Equal(t, len(srcEntries), len(dstEntries), "entry count differs: src=%d dst=%d", len(srcEntries), len(dstEntries))
	for rel, srcPath := range srcEntries {
		dstPath, ok := dstEntries[rel]
		require.True(t, ok, "missing %q in destination", rel)
		srcInfo, err := os.Lstat(srcPath)
		require.NoError(t, err)
		dstInfo, err := os.Lstat(dstPath)
		require.NoError(t, err)

		require.Equal(t, srcInfo.Mode()&os.ModeType, dstInfo.Mode()&os.ModeType, "type differs for %q", rel)
		switch {
		case srcInfo.Mode()&os.ModeSymlink != 0:
			srcTarget, err := os.Readlink(srcPath)
			require.NoError(t, err)
			dstTarget, err := os.Readlink(dstPath)
			require.NoError(t, err)
			assert.Equal(t, srcTarget, dstTarget, "symlink target differs for %q", rel)
		case srcInfo.IsDir():
			assert.Equal(t, srcInfo.Mode().Perm(), dstInfo.Mode().Perm(), "dir perm differs for %q", rel)
			assert.True(t, srcInfo.ModTime().Equal(dstInfo.ModTime()), "dir mtime differs for %q: src=%v dst=%v", rel, srcInfo.ModTime(), dstInfo.ModTime())
		default:
			assert.Equal(t, srcInfo.Mode().Perm(), dstInfo.Mode().Perm(), "file perm differs for %q", rel)
			srcBytes, err := os.ReadFile(srcPath)
			require.NoError(t, err)
			dstBytes, err := os.ReadFile(dstPath)
			require.NoError(t, err)
			assert.Equal(t, srcBytes, dstBytes, "file content differs for %q", rel)
			assert.True(t, srcInfo.ModTime().Equal(dstInfo.ModTime()), "file mtime differs for %q: src=%v dst=%v", rel, srcInfo.ModTime(), dstInfo.ModTime())
		}
	}
	// 不应残留临时文件/目录。
	for _, p := range dstEntries {
		base := filepath.Base(p)
		assert.NotContains(t, base, ".tmp-", "leftover temp entry: %s", p)
		assert.NotContains(t, base, ".link-", "leftover temp symlink: %s", p)
	}
}

func TestCopyDirRandomizedEquivalence(t *testing.T) {
	ctx := context.Background()
	for seed := int64(1); seed <= 12; seed++ {
		root := t.TempDir()
		g := &randTree{r: rand.New(rand.NewSource(seed)), t: t}
		src := filepath.Join(root, "src")
		require.NoError(t, os.Mkdir(src, 0o755))
		g.tree(src, 0)

		dst := filepath.Join(root, "dst")
		require.NoError(t, CopyDirWithOptions(ctx, src, dst, true, CopyOptions{NoSync: true}), "seed=%d", seed)
		assertTreesEqual(t, src, dst)
	}
}

func TestSyncNewFilesRandomizedStats(t *testing.T) {
	ctx := context.Background()
	for seed := int64(1); seed <= 8; seed++ {
		root := t.TempDir()
		g := &randTree{r: rand.New(rand.NewSource(seed)), t: t}
		src := filepath.Join(root, "src")
		require.NoError(t, os.Mkdir(src, 0o755))
		g.tree(src, 0)
		dst := filepath.Join(root, "dst")
		require.NoError(t, CopyDirWithOptions(ctx, src, dst, true, CopyOptions{NoSync: true}))

		// 统计已有目标中的非目录条目（同步时应全部计为 Skipped）。
		existing := collectEntries(t, dst)
		skipped := 0
		for _, p := range existing {
			info, err := os.Lstat(p)
			require.NoError(t, err)
			if !info.IsDir() {
				skipped++
			}
		}

		// 新增两个文件（一个在根，一个在已存在子目录内），并修改一个已有文件内容。
		writeFile(t, filepath.Join(src, "new-root.txt"), "new", 0o644)
		subdirs := []string{}
		for rel, p := range existing {
			info, _ := os.Lstat(p)
			if info.IsDir() && rel != "." {
				subdirs = append(subdirs, filepath.Join(src, rel))
				break
			}
		}
		if len(subdirs) == 0 {
			require.NoError(t, os.Mkdir(filepath.Join(src, "sub"), 0o755))
			subdirs = append(subdirs, filepath.Join(src, "sub"))
		}
		writeFile(t, filepath.Join(subdirs[0], "new-nested.txt"), "nested", 0o644)

		var modifiedSrc, modifiedDst string
		var oldContent []byte
		for rel, p := range existing {
			info, _ := os.Lstat(p)
			if info.Mode().IsRegular() && rel != "new-root.txt" {
				modifiedSrc = filepath.Join(src, rel)
				modifiedDst = p
				oldContent, _ = os.ReadFile(p)
				require.NoError(t, os.Chmod(modifiedSrc, 0o644))
				writeFile(t, modifiedSrc, "modified-after-copy", 0o644)
				break
			}
		}

		stats, err := SyncNewFiles(ctx, src, dst, true)
		require.NoError(t, err, "seed=%d", seed)
		assert.Equal(t, 2, stats.Copied, "seed=%d", seed)
		assert.Equal(t, skipped, stats.Skipped, "seed=%d", seed)
		assert.Empty(t, stats.Conflicts, "seed=%d", seed)
		assert.FileExists(t, filepath.Join(dst, "new-root.txt"))
		if modifiedDst != "" {
			content, err := os.ReadFile(modifiedDst)
			require.NoError(t, err)
			assert.Equal(t, oldContent, content, "existing file must not be overwritten, seed=%d", seed)
		}
	}
}

func TestConcurrentCopyAndSync(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0o755))
	writeFile(t, filepath.Join(src, "a.txt"), "a", 0o644)
	writeFile(t, filepath.Join(src, "b.txt"), "b", 0o644)

	done := make(chan error, 20)
	for i := 0; i < 10; i++ {
		go func(i int) {
			dst := filepath.Join(root, "copies", "dst-"+strconv.Itoa(i))
			done <- CopyDir(ctx, src, dst, true)
		}(i)
		go func(i int) {
			dst := filepath.Join(root, "syncs", "dst-"+strconv.Itoa(i))
			_, err := SyncNewFiles(ctx, src, dst, true)
			done <- err
		}(i)
	}
	for i := 0; i < 20; i++ {
		require.NoError(t, <-done)
	}
	for i := 0; i < 10; i++ {
		assert.FileExists(t, filepath.Join(root, "copies", "dst-"+strconv.Itoa(i), "a.txt"))
		assert.FileExists(t, filepath.Join(root, "syncs", "dst-"+strconv.Itoa(i), "b.txt"))
	}
}
