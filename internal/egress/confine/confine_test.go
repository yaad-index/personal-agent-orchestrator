//go:build linux

package confine

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

// actEnv names what the test binary, run as the confined command, checks from
// inside. It exits 0 when the check holds and says why on stderr when not.
const actEnv = "PAO_CONFINE_TEST_ACT"

func TestMain(m *testing.M) {
	if IsInner() {
		os.Exit(Inner())
	}
	if act := os.Getenv(actEnv); act != "" {
		os.Exit(inside(act))
	}
	os.Exit(m.Run())
}

func inside(act string) int {
	check := func(ok bool, format string, a ...any) int {
		if ok {
			return 0
		}
		_, _ = fmt.Fprintf(os.Stderr, format+"\n", a...)
		return 1
	}
	switch act {
	case "no-route":
		c, err := net.DialTimeout("tcp", "1.1.1.1:443", 2*time.Second)
		if c != nil {
			_ = c.Close()
		}
		if err == nil {
			return check(false, "reached the outside directly")
		}
		_, err = net.LookupHost("example.com")
		return check(err != nil, "resolved a name")
	case "bridge":
		c, err := net.DialTimeout("tcp", BridgeAddr, 2*time.Second)
		if err != nil {
			return check(false, "dial bridge: %v", err)
		}
		defer func() { _ = c.Close() }()
		_, _ = fmt.Fprintln(c, "ping")
		line, err := bufio.NewReader(c).ReadString('\n')
		return check(err == nil && line == "pong\n", "bridge answered %q, %v", line, err)
	case "forward":
		c, err := net.DialTimeout("tcp", os.Getenv("FORWARD_ADDR"), 2*time.Second)
		if err != nil {
			return check(false, "dial forward: %v", err)
		}
		defer func() { _ = c.Close() }()
		_, _ = fmt.Fprintln(c, "ping")
		line, err := bufio.NewReader(c).ReadString('\n')
		return check(err == nil && line == "pong\n", "forward answered %q, %v", line, err)
	case "private-tmp":
		// The host's /tmp and /dev/shm do not show; what is written to them
		// lands in the command's own; a kept path and pao's socket under the
		// host's /tmp still resolve.
		for _, p := range []string{os.Getenv("HOST_TMP_MARK"), os.Getenv("HOST_SHM_MARK")} {
			if p == "" {
				continue
			}
			if _, err := os.Stat(p); err == nil {
				return check(false, "%s, the host's, is visible", p)
			}
		}
		// Exclusive creation under a name of this run's own: a host file
		// left by anything else can neither fail the check nor be written.
		name := os.Getenv("INSIDE_NAME")
		if err := writeNew(filepath.Join("/tmp", name), "in"); err != nil {
			return check(false, "write /tmp: %v", err)
		}
		var st unix.Statfs_t
		if want, _ := strconv.ParseInt(os.Getenv("SHM_SIZE"), 10, 64); want > 0 {
			if err := writeNew(filepath.Join("/dev/shm", name), "in"); err != nil {
				return check(false, "write /dev/shm: %v", err)
			}
			if err := unix.Statfs("/dev/shm", &st); err != nil {
				return check(false, "statfs /dev/shm: %v", err)
			}
			if st.Type != unix.TMPFS_MAGIC || int64(st.Blocks)*st.Bsize != want {
				return check(false, "/dev/shm is type %x of %d bytes, want a tmpfs of %d", st.Type, int64(st.Blocks)*st.Bsize, want)
			}
		}
		if err := unix.Statfs("/tmp", &st); err != nil || st.Flags&unix.ST_NOSUID == 0 || st.Flags&unix.ST_NODEV == 0 {
			return check(false, "/tmp is not nosuid and nodev: flags %x, %v", st.Flags, err)
		}
		if b, err := os.ReadFile(os.Getenv("KEPT_FILE")); err != nil || string(b) != "kept" {
			return check(false, "a kept file under the host's /tmp reads %q, %v", b, err)
		}
		return inside("bridge")
	case "kept":
		if _, err := os.Stat(os.Getenv("HIDDEN_FILE")); err == nil {
			return check(false, "a file in the masked dir that is not kept is visible")
		}
		b, err := os.ReadFile(os.Getenv("KEPT_FILE"))
		if err != nil || string(b) != "mine" {
			return check(false, "a kept dir's file reads %q, %v", b, err)
		}
		return inside("forward")
	case "late":
		// Ready, then wait for the host to make the masked paths.
		marks := os.Getenv("MARK_DIR")
		if err := os.WriteFile(filepath.Join(marks, "ready"), nil, 0o600); err != nil {
			return check(false, "ready: %v", err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(marks, "made")); err == nil {
				break
			}
			if time.Now().After(deadline) {
				return check(false, "the host never made the paths")
			}
			time.Sleep(10 * time.Millisecond)
		}
		for _, p := range strings.Split(os.Getenv("LATE_PATHS"), ":") {
			if _, err := os.Stat(p); err == nil {
				return check(false, "%s, made after the start, is visible", p)
			}
		}
		b, err := os.ReadFile(os.Getenv("SIBLING"))
		if err != nil || string(b) != "sib" {
			return check(false, "a sibling reads %q, %v", b, err)
		}
		b, err = os.ReadFile(os.Getenv("SIBLING_LINK"))
		return check(err == nil && string(b) == "sib", "a sibling link reads %q, %v", b, err)
	case "taken-back":
		// Ready, then wait for the host to take the mounts back.
		marks := os.Getenv("MARK_DIR")
		if b, err := os.ReadFile(os.Getenv("HELD_FILE")); err != nil || string(b) != "held" {
			return check(false, "the held folder reads %q, %v, before", b, err)
		}
		if err := os.WriteFile(os.Getenv("WRITE_FILE"), []byte("w"), 0o600); err != nil {
			return check(false, "the folder held read-write is not writable before: %v", err)
		}
		if err := os.WriteFile(filepath.Join(marks, "ready"), nil, 0o600); err != nil {
			return check(false, "ready: %v", err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(marks, "done")); err == nil {
				break
			}
			if time.Now().After(deadline) {
				return check(false, "the host never took the mounts back")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if _, err := os.Stat(os.Getenv("HELD_FILE")); err == nil {
			return check(false, "the unmounted folder's file is still seen")
		}
		err := os.WriteFile(os.Getenv("WRITE_FILE"), []byte("again"), 0o600)
		return check(err != nil, "the folder made read-only is still writable")
	case "masked-socket":
		c, err := net.DialTimeout("unix", os.Getenv("MASKED_SOCKET"), time.Second)
		if c != nil {
			_ = c.Close()
		}
		return check(err != nil, "a masked socket still connects")
	case "submount":
		info, err := os.ReadFile("/proc/self/mountinfo")
		if err != nil {
			return check(false, "mountinfo: %v", err)
		}
		return check(slices.Contains(mountPoints(string(info)), os.Getenv("SUBMOUNT")), "%s is no longer a mount inside", os.Getenv("SUBMOUNT"))
	case "masked":
		b, err := os.ReadFile(os.Getenv("MASKED_FILE"))
		if err != nil || len(b) != 0 {
			return check(false, "masked file reads %q, %v", b, err)
		}
		ents, err := os.ReadDir(os.Getenv("MASKED_DIR"))
		if err != nil || len(ents) != 0 {
			return check(false, "masked dir lists %d, %v", len(ents), err)
		}
		b, err = os.ReadFile(os.Getenv("OPEN_FILE"))
		return check(err == nil && string(b) == "visible", "an unmasked file reads %q, %v", b, err)
	case "hidden":
		if ents, err := os.ReadDir(os.Getenv("HIDDEN_DIR")); err != nil || len(ents) != 0 {
			return check(false, "a hidden dir inside a kept one lists %d, %v", len(ents), err)
		}
		if _, err := os.Stat(os.Getenv("MISSING_DIR")); !errors.Is(err, os.ErrNotExist) {
			return check(false, "a hidden path that does not exist shows: %v", err)
		}
		b, err := os.ReadFile(os.Getenv("KEPT_FILE"))
		return check(err == nil && string(b) == "mine", "a kept dir's file reads %q, %v", b, err)
	case "identity":
		want, _ := strconv.Atoi(os.Getenv("WANT_UID"))
		if os.Getuid() != want {
			return check(false, "uid %d, want %d", os.Getuid(), want)
		}
		status, err := os.ReadFile("/proc/self/status")
		if err != nil {
			return check(false, "status: %v", err)
		}
		for _, l := range strings.Split(string(status), "\n") {
			if strings.HasPrefix(l, "CapEff:") {
				return check(strings.TrimSpace(strings.TrimPrefix(l, "CapEff:")) == "0000000000000000", "capabilities: %s", l)
			}
		}
		return check(false, "no CapEff line")
	case "processes":
		ents, err := os.ReadDir("/proc")
		if err != nil {
			return check(false, "proc: %v", err)
		}
		var pids []string
		for _, e := range ents {
			if _, err := strconv.Atoi(e.Name()); err == nil {
				pids = append(pids, e.Name())
			}
		}
		host := os.Getenv("HOST_PID")
		for _, p := range pids {
			if p == host {
				return check(false, "the host's test process is visible")
			}
		}
		return check(len(pids) <= 3, "sees %d processes: %v", len(pids), pids)
	case "env":
		return check(os.Getenv(stageEnv) == "", "the stage spec reached the command")
	case "exit7":
		return 7
	case "read-only":
		// named from the working directory, a kept directory with a
		// read-only one in it, and by its full path
		for _, f := range []string{filepath.Join(os.Getenv("RO_NAME"), "new"), filepath.Join(os.Getenv("RO_DIR"), "new"), os.Getenv("RO_FILE")} {
			err := os.WriteFile(f, []byte("x"), 0o600)
			if !errors.Is(err, syscall.EROFS) {
				return check(false, "wrote %s in a read-only path: %v", f, err)
			}
		}
		if err := os.Remove(os.Getenv("RO_SOCK")); !errors.Is(err, syscall.EROFS) {
			return check(false, "removed a socket in a read-only directory: %v", err)
		}
		if err := os.WriteFile("written", []byte("x"), 0o600); err != nil {
			return check(false, "the kept working directory is not writable: %v", err)
		}
		c, err := net.DialTimeout("unix", os.Getenv("RO_SOCK"), 2*time.Second)
		if err != nil {
			return check(false, "dial a socket in a read-only directory: %v", err)
		}
		defer func() { _ = c.Close() }()
		_, _ = fmt.Fprintln(c, "ping")
		line, err := bufio.NewReader(c).ReadString('\n')
		return check(err == nil && line == "pong\n", "the socket answered %q, %v", line, err)
	case "policy":
		path := os.Getenv("POLICY")
		data, err := os.ReadFile(filepath.Join(path, "settings"))
		if err != nil || string(data) != "managed" {
			return check(false, "policy: %q, %v", data, err)
		}
		if _, err := os.Stat(os.Getenv("SOURCE_FILE")); !errors.Is(err, os.ErrNotExist) {
			return check(false, "policy staging file visible: %v", err)
		}
		for _, dir := range []string{path, filepath.Dir(path)} {
			var st unix.Statfs_t
			if err := unix.Statfs(dir, &st); err != nil || st.Flags&unix.ST_RDONLY == 0 {
				return check(false, "expected a read-only mount at %s: %v", dir, err)
			}
		}
		data, err = os.ReadFile("/etc/hosts")
		return check(err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == os.Getenv("HOSTS"), "lost existing hosts file: %v", err)
	case "operational":
		// a person's operational folder, mounted by a tag from inside pao's
		// masked state, reads; the rest of the state stays hidden (ADR-0148
		// point 5)
		if _, err := os.Stat(os.Getenv("STATE_FILE")); err == nil {
			return check(false, "the rest of the state is seen")
		}
		b, err := os.ReadFile(filepath.Join(os.Getenv("OPS_AT"), "notices.jsonl"))
		if err != nil || !strings.Contains(string(b), `"kind":"task-done"`) {
			return check(false, "the notices read %q, %v", b, err)
		}
		b, err = os.ReadFile(filepath.Join(os.Getenv("OPS_AT"), "notices.jsonl.1"))
		return check(err == nil && strings.Contains(string(b), `"kind":"task-picked-up"`), "the rotated notices read %q, %v", b, err)
	case "placed":
		// a tag's folder inside the home, read-write and read-only; its own
		// path hidden (ADR-0121 point 5)
		if _, err := os.Stat(os.Getenv("SOURCE_FILE")); err == nil {
			return check(false, "the folder is seen at its own path too")
		}
		b, err := os.ReadFile(filepath.Join(os.Getenv("RW_AT"), "held"))
		if err != nil || string(b) != "held" {
			return check(false, "the read-write place reads %q, %v", b, err)
		}
		if err := os.WriteFile(filepath.Join(os.Getenv("RW_AT"), "new"), []byte("w"), 0o600); err != nil {
			return check(false, "the read-write place is not writable: %v", err)
		}
		b, err = os.ReadFile(filepath.Join(os.Getenv("RO_AT"), "held"))
		if err != nil || string(b) != "ro" {
			return check(false, "the read-only place reads %q, %v", b, err)
		}
		err = os.WriteFile(filepath.Join(os.Getenv("RO_AT"), "new"), []byte("w"), 0o600)
		return check(errors.Is(err, syscall.EROFS), "wrote in the read-only place: %v", err)
	}
	return check(false, "unknown act %q", act)
}

// available skips only where the kernel's own settings rule unprivileged user
// namespaces out. Where they allow them, a failing probe is a failure: the
// probe is what is under test, so it cannot also decide whether to test.
func available(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)
	if why := kernelForbids(); why != "" {
		t.Skipf("unprivileged user namespaces are off here: %s", why)
	}
	require.NoError(t, Available(self), "the kernel allows unprivileged user namespaces, so the probe must pass")
	return self
}

func kernelForbids() string {
	for file, bad := range map[string]string{
		"/proc/sys/kernel/apparmor_restrict_unprivileged_userns": "1",
		"/proc/sys/kernel/unprivileged_userns_clone":             "0",
		"/proc/sys/user/max_user_namespaces":                     "0",
	} {
		if b, err := os.ReadFile(file); err == nil && strings.TrimSpace(string(b)) == bad {
			return file + " is " + bad
		}
	}
	return ""
}

// proxy stands in for the egress proxy: it answers "pong" to a line.
func proxy(t *testing.T) string {
	t.Helper()
	sock := filepath.Join(testdir.Short(t), "proxy.sock")
	ln, err := net.Listen("unix", sock)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				if _, err := bufio.NewReader(c).ReadString('\n'); err == nil {
					_, _ = fmt.Fprintln(c, "pong")
				}
			}()
		}
	}()
	return sock
}

func run(t *testing.T, self string, s Spec, act string, env ...string) int {
	t.Helper()
	t.Setenv(actEnv, act)
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	s.Command = []string{self}
	code, err := Run(self, s)
	require.NoError(t, err)
	return code
}

func TestConfined(t *testing.T) {
	self := available(t)
	sock := proxy(t)
	dir := t.TempDir()
	maskedDir := filepath.Join(dir, "secrets")
	require.NoError(t, os.Mkdir(maskedDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(maskedDir, "token"), []byte("real"), 0o600))
	maskedFile := filepath.Join(dir, "host.sock-standin")
	require.NoError(t, os.WriteFile(maskedFile, []byte("hidden"), 0o600))
	openFile := filepath.Join(dir, "open")
	require.NoError(t, os.WriteFile(openFile, []byte("visible"), 0o600))
	spec := Spec{Socket: sock, Mask: []string{maskedDir, maskedFile, filepath.Join(dir, "missing")}}

	t.Run("nothing leaves but through the bridge", func(t *testing.T) {
		assert.Equal(t, 0, run(t, self, spec, "no-route"))
	})
	t.Run("the bridge reaches the proxy", func(t *testing.T) {
		assert.Equal(t, 0, run(t, self, spec, "bridge"))
	})
	t.Run("a forward reaches its socket", func(t *testing.T) {
		fwd := spec
		fwd.Forwards = []Forward{{Addr: "127.0.0.1:7777", Socket: proxy(t)}}
		assert.Equal(t, 0, run(t, self, fwd, "forward", "FORWARD_ADDR=127.0.0.1:7777"))
	})
	t.Run("a kept path stays visible inside a masked dir", func(t *testing.T) {
		state := testdir.Short(t)
		sock := filepath.Join(state, "gate.sock")
		ln, err := net.Listen("unix", sock)
		require.NoError(t, err)
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer func() { _ = c.Close() }()
					if _, err := bufio.NewReader(c).ReadString('\n'); err == nil {
						_, _ = fmt.Fprintln(c, "pong")
					}
				}()
			}
		}()
		own := filepath.Join(state, "temp", "agent-1")
		require.NoError(t, os.MkdirAll(own, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(own, "f"), []byte("mine"), 0o600))
		other := filepath.Join(state, "private.key")
		require.NoError(t, os.WriteFile(other, []byte("node key"), 0o600))
		kept := Spec{Socket: sock, Mask: []string{state}, Keep: []string{sock, own, filepath.Join(state, "absent")},
			Forwards: []Forward{{Addr: "127.0.0.1:7778", Socket: sock}}}
		assert.Equal(t, 0, run(t, self, kept, "kept", "HIDDEN_FILE="+other, "KEPT_FILE="+filepath.Join(own, "f"), "FORWARD_ADDR=127.0.0.1:7778"))
	})
	t.Run("a read-only path is seen and cannot be changed, however it is named", func(t *testing.T) {
		home := testdir.Short(t)
		work := filepath.Join(home, "work")
		require.NoError(t, os.MkdirAll(filepath.Join(work, ".settings"), 0o700))
		file := filepath.Join(home, "settings.json")
		require.NoError(t, os.WriteFile(file, []byte("{}"), 0o600))
		socks := filepath.Join(home, "sock")
		require.NoError(t, os.Mkdir(socks, 0o700))
		gate := filepath.Join(socks, "gate.sock")
		ln, err := net.Listen("unix", gate)
		require.NoError(t, err)
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer func() { _ = c.Close() }()
					if _, err := bufio.NewReader(c).ReadString('\n'); err == nil {
						_, _ = fmt.Fprintln(c, "pong")
					}
				}()
			}
		}()
		t.Chdir(work)
		ro := Spec{Socket: sock, Mask: []string{home}, Keep: []string{work},
			ReadOnly: []string{filepath.Join(work, ".settings"), file, socks}}
		assert.Equal(t, 0, run(t, self, ro, "read-only", "RO_NAME=.settings", "RO_DIR="+filepath.Join(work, ".settings"),
			"RO_FILE="+file, "RO_SOCK="+gate))
		assert.FileExists(t, filepath.Join(work, "written"))
		assert.NoFileExists(t, filepath.Join(work, ".settings", "new"))
		assert.FileExists(t, gate)
	})
	t.Run("a placed folder is seen inside the home, writable or not, and not at its own path", func(t *testing.T) {
		srv := t.TempDir()
		rw, ro := filepath.Join(srv, "data"), filepath.Join(srv, "docs")
		require.NoError(t, os.Mkdir(rw, 0o700))
		require.NoError(t, os.Mkdir(ro, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rw, "held"), []byte("held"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(ro, "held"), []byte("ro"), 0o600))
		home := t.TempDir()
		rwAt, roAt := filepath.Join(home, "data"), filepath.Join(home, "docs")
		require.NoError(t, os.Mkdir(rwAt, 0o700))
		require.NoError(t, os.Mkdir(roAt, 0o700))
		pl := Spec{Socket: sock, Mask: []string{rw, ro}, Keep: []string{home},
			Places: []Place{{From: rw, At: rwAt, Write: true}, {From: ro, At: roAt}}}
		assert.Equal(t, 0, run(t, self, pl, "placed", "SOURCE_FILE="+filepath.Join(rw, "held"), "RW_AT="+rwAt, "RO_AT="+roAt))
		assert.FileExists(t, filepath.Join(rw, "new"), "written through to the folder")
		assert.NoFileExists(t, filepath.Join(ro, "new"))
		entries, err := os.ReadDir(rwAt)
		require.NoError(t, err)
		assert.Empty(t, entries, "the home holds only the empty place it was mounted at")
	})
	t.Run("an operational folder in the masked state is read where its tag mounts it", func(t *testing.T) {
		state := t.TempDir()
		ops := filepath.Join(state, "operational", "alice")
		require.NoError(t, os.MkdirAll(ops, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(state, "identity.db"), []byte("secret"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(ops, "notices.jsonl"), []byte(`{"level":"info","kind":"task-done","text":"done"}`+"\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(ops, "notices.jsonl.1"), []byte(`{"level":"info","kind":"task-picked-up","text":"picked up"}`+"\n"), 0o600))
		home := t.TempDir()
		at := filepath.Join(home, "operational")
		require.NoError(t, os.Mkdir(at, 0o700))
		pl := Spec{Socket: sock, Mask: []string{state, ops}, Keep: []string{home}, Places: []Place{{From: ops, At: at}}}
		assert.Equal(t, 0, run(t, self, pl, "operational", "STATE_FILE="+filepath.Join(state, "identity.db"), "OPS_AT="+at))
	})
	t.Run("a hidden path stays hidden inside a kept directory", func(t *testing.T) {
		home := t.TempDir()
		kept := filepath.Join(home, ".backend")
		hidden := filepath.Join(kept, "skills")
		require.NoError(t, os.MkdirAll(filepath.Join(hidden, "theirs"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(kept, "state"), []byte("mine"), 0o600))
		missing := filepath.Join(kept, "commands")
		env := []string{"HIDDEN_DIR=" + hidden, "MISSING_DIR=" + missing, "KEPT_FILE=" + filepath.Join(kept, "state")}
		s := Spec{Socket: sock, Mask: []string{home}, Keep: []string{kept}, Hide: []string{hidden, missing}}
		assert.Equal(t, 0, run(t, self, s, "hidden", env...))
		assert.NoDirExists(t, missing, "nothing is made on the host for a missing path")
		masked := Spec{Socket: sock, Mask: []string{home, hidden}, Keep: []string{kept}}
		assert.NotEqual(t, 0, run(t, self, masked, "hidden", env...), "only masked, the kept directory brings it back: the check can fail")
	})
	t.Run("masked paths are hidden and the rest is not", func(t *testing.T) {
		assert.Equal(t, 0, run(t, self, spec, "masked", "MASKED_DIR="+maskedDir, "MASKED_FILE="+maskedFile, "OPEN_FILE="+openFile))
		b, err := os.ReadFile(filepath.Join(maskedDir, "token"))
		require.NoError(t, err)
		assert.Equal(t, "real", string(b), "the host's own view is untouched")
	})
	t.Run("a masked path made after the start stays unseen", func(t *testing.T) {
		late := func(t *testing.T, masked bool) int {
			parent := testdir.Short(t)
			marks := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(parent, "sib"), []byte("sib"), 0o600))
			require.NoError(t, os.Symlink("sib", filepath.Join(parent, "lnk")))
			sock := filepath.Join(parent, "late.sock")
			deep := filepath.Join(parent, "nodir", "late.sock")
			// A masked link whose target, elsewhere, does not exist yet.
			elsewhere := filepath.Join(testdir.Short(t), "target.sock")
			dangling := filepath.Join(parent, "dangling")
			require.NoError(t, os.Symlink(elsewhere, dangling))
			s := spec
			if masked {
				s.Mask = append(append([]string{}, spec.Mask...), sock, deep, dangling)
			}
			t.Setenv("MARK_DIR", marks)
			t.Setenv("LATE_PATHS", sock+":"+deep+":"+dangling)
			t.Setenv("SIBLING", filepath.Join(parent, "sib"))
			t.Setenv("SIBLING_LINK", filepath.Join(parent, "lnk"))
			t.Setenv(actEnv, "late")
			s.Command = []string{self}
			done := make(chan int, 1)
			go func() {
				code, err := Run(self, s)
				assert.NoError(t, err)
				done <- code
			}()
			require.Eventually(t, func() bool {
				_, err := os.Stat(filepath.Join(marks, "ready"))
				return err == nil
			}, 10*time.Second, 10*time.Millisecond)
			ln, err := net.Listen("unix", sock)
			require.NoError(t, err)
			t.Cleanup(func() { _ = ln.Close() })
			require.NoError(t, os.Mkdir(filepath.Dir(deep), 0o700))
			require.NoError(t, os.WriteFile(deep, nil, 0o600))
			require.NoError(t, os.WriteFile(elsewhere, nil, 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(marks, "made"), nil, 0o600))
			return <-done
		}
		assert.Equal(t, 0, late(t, true))
		assert.NotEqual(t, 0, late(t, false), "unmasked, the late socket shows: the check can fail")
	})
	t.Run("a masked socket cannot be reached", func(t *testing.T) {
		live := proxy(t)
		c, err := net.Dial("unix", live)
		require.NoError(t, err, "the socket answers on the host")
		_ = c.Close()
		masked := spec
		masked.Mask = append(append([]string{}, spec.Mask...), live)
		assert.Equal(t, 0, run(t, self, masked, "masked-socket", "MASKED_SOCKET="+live))
		assert.NotEqual(t, 0, run(t, self, spec, "masked-socket", "MASKED_SOCKET="+live), "unmasked, it connects: the check can fail")
	})
	t.Run("a shadowed directory keeps the mounts below it", func(t *testing.T) {
		info, err := os.ReadFile("/proc/self/mountinfo")
		require.NoError(t, err)
		var sub string
		for _, m := range mountPoints(string(info)) {
			if strings.HasPrefix(m, "/run/") {
				sub = m
				break
			}
		}
		if sub == "" {
			t.Skip("no mount below /run on this host to check")
		}
		// A missing path in /run shadows /run itself, inside only.
		shadowed := spec
		shadowed.Mask = append(append([]string{}, spec.Mask...), "/run/pao-confine-test-missing")
		assert.Equal(t, 0, run(t, self, shadowed, "submount", "SUBMOUNT="+sub))
	})
	t.Run("the command runs as the caller, with no capability", func(t *testing.T) {
		assert.Equal(t, 0, run(t, self, spec, "identity", "WANT_UID="+strconv.Itoa(os.Getuid())))
	})
	t.Run("the command sees only its own processes", func(t *testing.T) {
		assert.Equal(t, 0, run(t, self, spec, "processes", "HOST_PID="+strconv.Itoa(os.Getpid())))
	})
	t.Run("the stage spec does not reach the command", func(t *testing.T) {
		assert.Equal(t, 0, run(t, self, spec, "env"))
	})
	t.Run("the command's exit status comes back", func(t *testing.T) {
		assert.Equal(t, 7, run(t, self, spec, "exit7"))
	})
}

func TestPolicyMount(t *testing.T) {
	self := available(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "settings")
	require.NoError(t, os.WriteFile(source, []byte("managed"), 0600))
	hosts, err := os.ReadFile("/etc/hosts")
	require.NoError(t, err)
	dest := "/etc/pao-test-" + rand.Text()
	spec := Spec{Socket: proxy(t), Keep: []string{dir}, Policy: &Place{From: dir, At: dest}}
	require.Equal(t, 0, run(t, self, spec, "policy", "POLICY="+dest, "SOURCE_FILE="+source, fmt.Sprintf("HOSTS=%x", sha256.Sum256(hosts))))
	_, err = os.Lstat(dest)
	require.ErrorIs(t, err, os.ErrNotExist)
	// Even a mask must not make an existing host policy eligible.
	spec.Policy.At = "/etc/hosts"
	spec.Mask = append(spec.Mask, "/etc/hosts")
	require.Equal(t, 125, run(t, self, spec, "exit7"))
	data, err := os.ReadFile("/etc/hosts")
	require.NoError(t, err)
	require.Equal(t, hosts, data)
}

func TestRefuseInvalidPolicy(t *testing.T) {
	for _, at := range []string{"", "relative", "/etc", "/etc/", "/etc/../other", "/etc/policy/nested", "/etc/passwd", "/other/policy"} {
		require.Error(t, checkPolicy(Place{From: "/staged", At: at}), at)
	}
	for _, from := range []string{"", "relative", "/", "/etc", "/tmp/../other"} {
		require.Error(t, checkPolicy(Place{From: from, At: "/etc/pao-test"}), from)
	}
	require.Error(t, checkPolicy(Place{From: "/staged", At: "/etc/pao-test", Write: true}))
}

func TestRunNeedsACommandAndASocket(t *testing.T) {
	_, err := Run("/bin/true", Spec{Socket: "/x"})
	assert.Error(t, err)
	_, err = Run("/bin/true", Spec{Command: []string{"true"}})
	assert.Error(t, err)
	for _, f := range []Forward{{Addr: "10.0.0.1:80", Socket: "/x"}, {Addr: BridgeAddr, Socket: "/x"}, {Addr: "127.0.0.1:80"}, {Addr: "nope", Socket: "/x"}} {
		_, err = Run("/bin/true", Spec{Socket: "/x", Command: []string{"true"}, Forwards: []Forward{f}})
		assert.Error(t, err, "%+v", f)
	}
}

// mountPoints lists the mount points in a mountinfo text.
func mountPoints(info string) []string {
	var out []string
	for _, l := range strings.Split(info, "\n") {
		if f := strings.Fields(l); len(f) > 4 {
			out = append(out, f[4])
		}
	}
	return out
}

// A folder put back over its mask can be taken back while the command runs,
// by entering its namespaces from the host: unmounted, the mask shows again;
// remounted read-only, it can no longer be written (ADR-0112 point 6).
func TestAMountIsTakenBackWhileTheCommandRuns(t *testing.T) {
	self := available(t)
	sock := proxy(t)
	dir := t.TempDir()
	held, rw := filepath.Join(dir, "held"), filepath.Join(dir, "rw")
	require.NoError(t, os.Mkdir(held, 0o700))
	require.NoError(t, os.Mkdir(rw, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(held, "f"), []byte("held"), 0o600))
	marks := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "ns.pid")
	spec := Spec{Socket: sock, Mask: []string{held, rw}, Keep: []string{held, rw, marks}, PidFile: pidFile}

	done := make(chan int, 1)
	go func() {
		done <- run(t, self, spec, "taken-back", "MARK_DIR="+marks, "HELD_FILE="+filepath.Join(held, "f"), "WRITE_FILE="+filepath.Join(rw, "w"))
	}()
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(marks, "ready"))
		return err == nil
	}, 10*time.Second, 10*time.Millisecond)
	raw, err := os.ReadFile(pidFile)
	require.NoError(t, err)
	pid, err := strconv.Atoi(string(raw))
	require.NoError(t, err)
	require.NoError(t, Unmount(pid, held))
	require.NoError(t, RemountReadOnly(pid, rw))
	require.NoError(t, os.WriteFile(filepath.Join(marks, "done"), nil, 0o600))
	assert.Equal(t, 0, <-done)
	b, err := os.ReadFile(filepath.Join(rw, "w"))
	require.NoError(t, err)
	assert.Equal(t, "w", string(b), "the write before went to the folder itself")

	assert.ErrorContains(t, Unmount(0, held), "no namespace to enter")
}

// A confined command given a temp folder has it as its /tmp, and a private
// capped tmpfs as its /dev/shm: nothing of the host's shows, nothing it
// writes there reaches the host's, and what pao keeps for it under the host's
// /tmp, its proxy's socket among it, still resolves (#1153).
func TestAPrivateTmpAndDevShm(t *testing.T) {
	self := available(t)
	// What pao keeps for the command, here under the host's /tmp, as a node
	// whose state folder is there would have it. The namespace probe does
	// not need the host's /tmp, so its absence is a skip, not a failure.
	if st, err := os.Stat("/tmp"); err != nil || !st.IsDir() {
		t.Skipf("the fixture needs the host's /tmp: %v", err)
	}
	hostSide, err := os.MkdirTemp("/tmp", "pao-confine-")
	if err != nil {
		t.Skipf("the fixture cannot use the host's /tmp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(hostSide) })
	// Names of this run's own for what the command writes and for the
	// missing mask, so no host file of a fixed name can be hit.
	name := filepath.Base(hostSide)
	sockDir := filepath.Join(hostSide, "egress")
	require.NoError(t, os.Mkdir(sockDir, 0o700))
	sock := filepath.Join(sockDir, "p.sock")
	ln, err := net.Listen("unix", sock)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				if _, err := bufio.NewReader(c).ReadString('\n'); err == nil {
					_, _ = fmt.Fprintln(c, "pong")
				}
			}()
		}
	}()
	kept := filepath.Join(hostSide, "work")
	require.NoError(t, os.Mkdir(kept, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(kept, "f"), []byte("kept"), 0o600))
	hostMark := filepath.Join(hostSide, "host-only")
	require.NoError(t, os.WriteFile(hostMark, nil, 0o600))
	// /dev/shm is checked only where the host has one, as privateShm mounts
	// one only there.
	var shmMark string
	var size int64
	if st, err := os.Stat("/dev/shm"); err == nil && st.IsDir() {
		size = 8 << 20
		if f, err := os.CreateTemp("/dev/shm", "pao-confine-"); err == nil {
			shmMark = f.Name()
			_ = f.Close()
			t.Cleanup(func() { _ = os.Remove(shmMark) })
		}
	}

	own := t.TempDir()
	missing := filepath.Join("/tmp", name+"-missing")
	spec := Spec{Socket: sock, Tmp: own, ShmSize: size,
		// pao masks its state folder and its tmux socket folder, here under
		// the host's /tmp: the private /tmp hides them already.
		Mask: []string{hostSide, missing},
		Keep: []string{kept},
		// The test binary, the command here, is built under the host's /tmp.
		ReadOnly: []string{sockDir, filepath.Dir(self)}}
	// setup returns to the working directory last; the checkout may sit
	// under the host's /tmp, out of sight, so start from a kept folder.
	t.Chdir(kept)
	require.Equal(t, 0, run(t, self, spec, "private-tmp",
		"HOST_TMP_MARK="+hostMark, "HOST_SHM_MARK="+shmMark, "KEPT_FILE="+filepath.Join(kept, "f"),
		"SHM_SIZE="+strconv.FormatInt(size, 10), "INSIDE_NAME="+name+"-inside"))

	b, err := os.ReadFile(filepath.Join(own, name+"-inside"))
	require.NoError(t, err, "what it wrote to /tmp is in its temp folder")
	assert.Equal(t, "in", string(b))
	for _, p := range []string{filepath.Join("/tmp", name+"-inside"), filepath.Join("/dev/shm", name+"-inside"), missing} {
		_, err := os.Lstat(p)
		assert.ErrorIs(t, err, fs.ErrNotExist, "%s must not reach the host's", p)
	}
}

// writeNew writes data to a file that must not exist yet.
func writeNew(path, data string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
