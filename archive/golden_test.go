package archive

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestGoldenCLIArchives(t *testing.T) {
	unixOnly(t)
	cases := []struct {
		name       string
		src        string
		decompress func(string, string, ...ArchiveOption) error
		validate   func(string, ...ArchiveOption) (string, error)
		hardlink   bool
	}{
		{name: "zip", src: "testdata/cli.zip", decompress: Unzip, validate: ValidateSingleDirZip},
		{name: "tar.gz", src: "testdata/cli.tar.gz", decompress: UntarGz, validate: ValidateSingleDirTarGz, hardlink: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			top, err := tc.validate(tc.src)
			if err != nil {
				t.Fatalf("validate: %v", err)
			}
			if top != "sample" {
				t.Fatalf("top-level = %q, want sample", top)
			}

			out := t.TempDir()
			if err := tc.decompress(tc.src, out, WithPreserveExecutable(true)); err != nil {
				t.Fatalf("decompress: %v", err)
			}
			if data := mustRead(t, filepath.Join(out, "sample", "hello.txt")); data != "hello from a real archive\n" {
				t.Fatalf("hello.txt = %q", data)
			}
			got, err := os.ReadFile(filepath.Join(out, "sample", "sub", "data.bin"))
			if err != nil {
				t.Fatal(err)
			}
			want := make([]byte, 256)
			for i := range want {
				want[i] = byte(i)
			}
			if !bytes.Equal(got, want) {
				t.Fatal("data.bin content mismatch")
			}
			execInfo, err := os.Stat(filepath.Join(out, "sample", "exec.sh"))
			if err != nil {
				t.Fatal(err)
			}
			if execInfo.Mode().Perm()&0o100 == 0 {
				t.Fatalf("exec.sh mode = %v, want executable bit", execInfo.Mode().Perm())
			}
			link, err := os.Readlink(filepath.Join(out, "sample", "link.txt"))
			if err != nil {
				t.Fatalf("readlink: %v", err)
			}
			if link != "hello.txt" {
				t.Fatalf("link target = %q", link)
			}
			if tc.hardlink {
				helloInfo, err := os.Stat(filepath.Join(out, "sample", "hello.txt"))
				if err != nil {
					t.Fatal(err)
				}
				hardInfo, err := os.Stat(filepath.Join(out, "sample", "hard.txt"))
				if err != nil {
					t.Fatal(err)
				}
				if !os.SameFile(helloInfo, hardInfo) {
					t.Fatal("hard.txt is not a hard link to hello.txt")
				}
			}
		})
	}
}

func TestGoldenCLIArchivesWithoutExecutable(t *testing.T) {
	unixOnly(t)
	out := t.TempDir()
	if err := Unzip("testdata/cli.zip", out); err != nil {
		t.Fatalf("unzip: %v", err)
	}
	info, err := os.Stat(filepath.Join(out, "sample", "exec.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("exec.sh mode = %v, want 0600", info.Mode().Perm())
	}
}
