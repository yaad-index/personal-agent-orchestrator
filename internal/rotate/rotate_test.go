package rotate

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func lines(t *testing.T, f File) []string {
	t.Helper()
	var out []string
	err := f.Locked(func() error {
		files, err := f.Files()
		if err != nil {
			return err
		}
		for _, p := range files {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out = append(out, strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")...)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRotatesAtTheLimitAndKeepsTheCount(t *testing.T) {
	dir := t.TempDir()
	f := File{Path: filepath.Join(dir, "notices.jsonl"), MaxSize: 20, Keep: 2}
	for i := range 10 {
		if err := f.Append([]byte(fmt.Sprintf("line %04d\n", i))); err != nil { // 10 bytes each
			t.Fatal(err)
		}
	}
	// Two lines a file: the live one, .1 and .2; .3 never kept.
	for name, want := range map[string]string{
		"notices.jsonl":   "line 0008\nline 0009\n",
		"notices.jsonl.1": "line 0006\nline 0007\n",
		"notices.jsonl.2": "line 0004\nline 0005\n",
	} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != want {
			t.Errorf("%s = %q, %v; want %q", name, b, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "notices.jsonl.3")); !os.IsNotExist(err) {
		t.Errorf("a file beyond the kept count is there: %v", err)
	}
	got := lines(t, f)
	if len(got) != 6 || got[0] != "line 0004" || got[5] != "line 0009" {
		t.Errorf("read oldest first = %q", got)
	}
}

func TestAWriteLargerThanTheLimitGoesWholeIntoAFreshFile(t *testing.T) {
	dir := t.TempDir()
	f := File{Path: filepath.Join(dir, "log"), MaxSize: 4, Keep: 1}
	for _, s := range []string{"a\n", "0123456789\n", "b\n"} {
		if err := f.Append([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if got := lines(t, f); strings.Join(got, ",") != "0123456789,b" {
		t.Errorf("lines = %q", got)
	}
}

func TestDefaultsAndMode(t *testing.T) {
	f := File{Path: filepath.Join(t.TempDir(), "log")}
	if f.maxSize() != DefaultMaxSize || f.keep() != DefaultKeep {
		t.Fatalf("defaults = %d, %d", f.maxSize(), f.keep())
	}
	if err := f.Append([]byte("x\n")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(f.Path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", info.Mode(), err)
	}
}

// A restart is a new File value over the same path: it carries on from what is
// on disk, rotating at the same limit and keeping the same count.
func TestRotationCarriesOnAcrossARestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log")
	for i := range 9 {
		f := File{Path: path, MaxSize: 20, Keep: 3} // a fresh process each write
		if err := f.Append([]byte(fmt.Sprintf("line %04d\n", i))); err != nil {
			t.Fatal(err)
		}
	}
	got := lines(t, File{Path: path, MaxSize: 20, Keep: 3})
	if len(got) != 7 || got[0] != "line 0002" || got[6] != "line 0008" {
		t.Errorf("lines after restarts = %q", got)
	}
}

// A restart with a smaller Keep deletes the rotated files beyond it at the
// next rotation; Files would not list them, so the directory is read.
func TestARestartWithALowerKeepPrunesTheFilesBeyondIt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log")
	for i := range 4 {
		if err := (File{Path: path, MaxSize: 10, Keep: 3}).Append([]byte(fmt.Sprintf("old %04d\n", i))); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"log.1", "log.2", "log.3"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("before the restart: %v", err)
		}
	}
	for i := range 4 {
		if err := (File{Path: path, MaxSize: 10, Keep: 1}).Append([]byte(fmt.Sprintf("new %04d\n", i))); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"log", "log.1", "log.lock"}; !slices.Equal(names, want) {
		t.Errorf("files after lowering keep = %q, want %q", names, want)
	}
	if got := lines(t, File{Path: path, MaxSize: 10, Keep: 1}); !slices.Equal(got, []string{"new 0002", "new 0003"}) {
		t.Errorf("lines = %q", got)
	}
}

// helperEnv makes the test binary a second writer of the same log, standing in
// for the supervisor and the daemon writing it across a handoff.
const helperEnv = "PAO_ROTATE_HELPER"

func TestMain(m *testing.M) {
	if spec := os.Getenv(helperEnv); spec != "" {
		path, n, _ := strings.Cut(spec, "|")
		count, _ := strconv.Atoi(n)
		f := File{Path: path, MaxSize: 200, Keep: 1000}
		for i := range count {
			if err := f.Append([]byte(fmt.Sprintf("child %04d\n", i))); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestTwoProcessesShareOneRotation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log")
	const each = 300
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), helperEnv+"="+path+"|"+strconv.Itoa(each))
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f := File{Path: path, MaxSize: 200, Keep: 1000}
			for i := range each {
				if err := f.Append([]byte(fmt.Sprintf("p%d %04d\n", g, i))); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	f := File{Path: path, MaxSize: 200, Keep: 1000}
	seen := map[string]bool{}
	for _, l := range lines(t, f) {
		if seen[l] {
			t.Fatalf("line %q twice", l)
		}
		seen[l] = true
	}
	if len(seen) != 3*each {
		t.Fatalf("%d lines kept, want %d: a rotation lost some", len(seen), 3*each)
	}
	files, _ := f.Files()
	for _, p := range files {
		info, _ := os.Stat(p)
		if info.Size() > 200 {
			t.Errorf("%s is %d bytes, past the limit", p, info.Size())
		}
		fh, _ := os.Open(p)
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			if len(sc.Text()) != 10 && len(sc.Text()) != 7 {
				t.Errorf("torn line %q in %s", sc.Text(), p)
			}
		}
		_ = fh.Close()
	}
}
