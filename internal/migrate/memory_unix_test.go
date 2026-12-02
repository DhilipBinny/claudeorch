//go:build !windows

package migrate

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestLoadMemoryFiles_SkipsNonRegularFiles(t *testing.T) {
	dir := t.TempDir()
	writeRawMemory(t, dir, "real.md", "plain\n")
	if err := syscall.Mkfifo(filepath.Join(dir, "memory", "pipe.md"), 0o600); err != nil {
		t.Fatal(err)
	}

	files, err := LoadMemoryFiles(dir)

	if err != nil {
		t.Fatal(err)
	}
	if got := filenames(files); got != "real.md" {
		t.Errorf("files = %q, want real.md only (a FIFO would block the read)", got)
	}
}

func TestCopyMemoryFiles_NeverWritesThroughDanglingSymlink(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeRawMemory(t, src, "rule.md", "rule body\n")
	outside := filepath.Join(t.TempDir(), "planted.md")
	if err := os.MkdirAll(filepath.Join(dst, "memory"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dst, "memory", "rule.md")); err != nil {
		t.Fatal(err)
	}

	skipped, err := CopyMemoryFiles(src, dst, []MemoryFile{{Filename: "rule.md"}})

	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 1 {
		t.Errorf("skipped = %v, want rule.md skipped", skipped)
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Errorf("symlink target was created: %v", err)
	}
}
