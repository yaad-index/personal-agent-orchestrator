//go:build unix

package egress

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveDirLeavesAFileAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "point")
	if err := os.WriteFile(path, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := removeDir(path); err == nil {
		t.Fatal("removeDir removed a file")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "keep me" {
		t.Fatalf("file after removeDir = %q, %v; want its contents kept", got, err)
	}
}

func TestRemoveDirRemovesAnEmptyFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "point")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := removeDir(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("folder still there after removeDir: %v", err)
	}
}
