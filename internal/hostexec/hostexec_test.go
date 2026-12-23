package hostexec

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSSH writes a stand-in for ssh that runs body under sh.
func fakeSSH(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ssh")
	require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700))
	return p
}

func target() Target {
	return Target{Host: "web1", User: "deploy", KnownHosts: "web1 ssh-ed25519 AAAAkey", Key: "web1-key"}
}

func runner(t *testing.T, ssh string) *Runner {
	t.Helper()
	return &Runner{SSH: ssh, Dir: filepath.Join(t.TempDir(), "exec"), Resolve: func(name string) ([]byte, error) {
		if name != "web1-key" {
			return nil, fmt.Errorf("no secret %q", name)
		}
		return []byte("PRIVATE KEY\n"), nil
	}}
}

// arg returns the value of the ssh -o option named key in args.
func optionValue(args []string, key string) string {
	for i, a := range args {
		if a == "-o" && i+1 < len(args) {
			if v, ok := strings.CutPrefix(args[i+1], key+"="); ok {
				return v
			}
		}
	}
	return ""
}

func TestSshIsRunPinnedWithNothingOfPaosEnvironment(t *testing.T) {
	ssh := fakeSSH(t, `for a in "$@"; do printf '%s\n' "$a"; done; env | sort >&2`)
	r := runner(t, ssh)
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	t.Setenv("PAO_TOKEN", "secret-token")
	res, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"apt-get", "install", "-y", "it's $x"}})
	require.NoError(t, err)
	require.Nil(t, res.Failure)
	args := strings.Split(strings.TrimSuffix(string(res.Stdout), "\n"), "\n")

	assert.Equal(t, []string{"-F", "/dev/null"}, args[:2], "no ssh configuration is read")
	for key, want := range map[string]string{
		"IdentitiesOnly": "yes", "IdentityAgent": "none", "BatchMode": "yes", "StrictHostKeyChecking": "yes",
		"GlobalKnownHostsFile": "/dev/null", "UpdateHostKeys": "no", "ProxyCommand": "none", "ProxyJump": "none",
		"ControlMaster": "no", "ControlPath": "none", "PermitLocalCommand": "no", "ForwardAgent": "no",
		"ClearAllForwardings": "yes", "RequestTTY": "no", "User": "deploy", "Port": "22",
		"CertificateFile": "none", "ForwardX11": "no", "Tunnel": "no", "ConnectTimeout": "15", "LogLevel": "ERROR",
		"HostKeyAlias": "web1",
	} {
		assert.Equal(t, want, optionValue(args, key), key)
	}
	assert.Equal(t, []string{"-T", "--", "web1", `'apt-get' 'install' '-y' 'it'\''s $x'`}, args[len(args)-4:])
	assert.Equal(t, "LANG=C\nPATH=/usr/bin:/bin\nPWD="+filepath.Dir(optionValue(args, "IdentityFile"))+"\n", strings.ReplaceAll(string(res.Stderr), "SHLVL=1\n", ""),
		"no agent socket, no token, nothing else of pao's")
}

func TestTheKeyAndHostKeysExistForTheRunAloneReadableByTheNodeUserAlone(t *testing.T) {
	ssh := fakeSSH(t, `for a in "$@"; do case "$a" in IdentityFile=*) k=${a#IdentityFile=};; UserKnownHostsFile=*) h=${a#UserKnownHostsFile=};; esac; done
stat -c '%a %n' "$(dirname "$k")" "$k" "$h"; cat "$k" "$h"`)
	r := runner(t, ssh)
	res, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"uptime"}})
	require.NoError(t, err)
	lines := strings.Split(string(res.Stdout), "\n")
	assert.True(t, strings.HasPrefix(lines[0], "700 "), lines[0])
	assert.True(t, strings.HasPrefix(lines[1], "600 "), lines[1])
	assert.True(t, strings.HasPrefix(lines[2], "600 "), lines[2])
	assert.Equal(t, "PRIVATE KEY", lines[3])
	assert.Equal(t, "web1 ssh-ed25519 AAAAkey", lines[4])

	left, err := os.ReadDir(r.Dir)
	require.NoError(t, err)
	assert.Empty(t, left, "gone once the run ends")
	st, err := os.Stat(r.Dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), st.Mode().Perm())
}

func TestARunThatCannotStartSafelyNeverStarts(t *testing.T) {
	ran := filepath.Join(t.TempDir(), "ran")
	ssh := fakeSSH(t, "touch "+ran)
	for name, c := range map[string]struct {
		mutate func(*Run)
		want   string
	}{
		"no host key": {func(r *Run) { r.KnownHosts = " \n" }, "never trusts the first one"},
		"host":        {func(r *Run) { r.Host = "-oProxyCommand=x" }, "host"},
		"user":        {func(r *Run) { r.User = "a b" }, "user"},
		"port":        {func(r *Run) { r.Port = "22x" }, "port"},
		"key name":    {func(r *Run) { r.Key = "" }, "no key"},
		"argv":        {func(r *Run) { r.Argv = nil }, "no command"},
		"unknown key": {func(r *Run) { r.Key = "other" }, "no secret"},
	} {
		run := Run{Target: target(), Argv: []string{"uptime"}}
		c.mutate(&run)
		r := runner(t, ssh)
		_, err := r.Run(context.Background(), run)
		assert.ErrorContains(t, err, c.want, name)
		left, _ := os.ReadDir(r.Dir)
		assert.Empty(t, left, "%s: nothing left behind", name)
	}
	_, err := os.Stat(ran)
	assert.True(t, os.IsNotExist(err), "ssh was never run")

	r := runner(t, ssh)
	r.Resolve = func(string) ([]byte, error) { return nil, nil }
	_, err = r.Run(context.Background(), Run{Target: target(), Argv: []string{"uptime"}})
	assert.ErrorContains(t, err, "empty")

	_, err = r.Run(context.Background(), Run{Target: target(), Argv: []string{"uptime"}, Resolve: func(string) ([]byte, error) { return nil, errors.New("not this version's key") }})
	assert.ErrorContains(t, err, "not this version's key", "a run's own resolver takes the runner's place")
	r.Resolve = nil
	_, err = r.Run(context.Background(), Run{Target: target(), Argv: []string{"uptime"}})
	assert.ErrorContains(t, err, "no way to resolve")
}

func TestARunPastItsTimeIsEndedWithEverythingItStarted(t *testing.T) {
	pidfile := filepath.Join(t.TempDir(), "child")
	ssh := fakeSSH(t, "sleep 30 & echo $! > "+pidfile+"; echo started; wait")
	r := runner(t, ssh)
	r.Timeout = 300 * time.Millisecond
	start := time.Now()
	res, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
	require.NoError(t, err)
	require.NotNil(t, res.Failure)
	assert.Equal(t, ClassTimeout, res.Failure.Class)
	assert.Equal(t, -1, res.Exit)
	assert.Equal(t, "started\n", string(res.Stdout), "what it produced is kept")
	assert.Less(t, time.Since(start), 5*time.Second)

	b, err := os.ReadFile(pidfile)
	require.NoError(t, err)
	var pid int
	_, err = fmt.Sscan(string(b), &pid)
	require.NoError(t, err)
	assert.Eventually(t, func() bool {
		// gone, or a zombie no one reaps here
		st, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		return err != nil || strings.Contains(string(st), ") Z ")
	}, 2*time.Second, 20*time.Millisecond, "the command's own children are killed with it")
}

func TestARunPastItsOutputCapIsEndedKeepingTheCap(t *testing.T) {
	ssh := fakeSSH(t, `i=0; while [ $i -lt 100000 ]; do echo xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx; echo yyyy >&2; i=$((i+1)); done; sleep 30`)
	r := runner(t, ssh)
	r.MaxOutput = 1000
	res, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
	require.NoError(t, err)
	require.NotNil(t, res.Failure)
	assert.Equal(t, ClassOutput, res.Failure.Class)
	assert.Equal(t, 1000, len(res.Stdout)+len(res.Stderr))
}

func TestARunItsCallerEndsIsCanceled(t *testing.T) {
	ssh := fakeSSH(t, "sleep 30")
	r := runner(t, ssh)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	res, err := r.Run(ctx, Run{Target: target(), Argv: []string{"x"}})
	require.NoError(t, err)
	require.NotNil(t, res.Failure)
	assert.Equal(t, ClassCanceled, res.Failure.Class)
}

func TestRunsBeyondTheConcurrencyCapAreRefusedNotQueued(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "go")
	ssh := fakeSSH(t, "while [ ! -e "+gate+" ]; do sleep 0.02; done")
	r := runner(t, ssh)
	r.Concurrent = 1
	first := make(chan Result)
	go func() {
		res, _ := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
		first <- res
	}()
	require.Eventually(t, func() bool { return r.underWay() == 1 }, 2*time.Second, 10*time.Millisecond)
	start := time.Now()
	res, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
	require.NoError(t, err)
	require.NotNil(t, res.Failure)
	assert.Equal(t, ClassBusy, res.Failure.Class)
	assert.Less(t, time.Since(start), time.Second, "refused at once, not after waiting")

	require.NoError(t, os.WriteFile(gate, nil, 0o600))
	assert.Nil(t, (<-first).Failure)
	res, err = r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
	require.NoError(t, err)
	assert.Nil(t, res.Failure, "the slot is free again")
}

func TestStdinIsTheGivenBytesOrNothing(t *testing.T) {
	ssh := fakeSSH(t, "cat")
	r := runner(t, ssh)
	res, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"bash", "-s"}, Stdin: []byte("echo hi\n")})
	require.NoError(t, err)
	assert.Equal(t, "echo hi\n", string(res.Stdout))
	res, err = r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
	require.NoError(t, err)
	assert.Empty(t, res.Stdout, "the null device, never pao's own stdin")
}

func TestTheCommandsExitStatusIsReturned(t *testing.T) {
	r := runner(t, fakeSSH(t, "echo out; echo err >&2; exit 3"))
	res, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
	require.NoError(t, err)
	assert.Nil(t, res.Failure)
	assert.Equal(t, 3, res.Exit)
	assert.Equal(t, "out\n", string(res.Stdout))
	assert.Equal(t, "err\n", string(res.Stderr))
}

func TestAnSshThatCannotBeRunIsAnError(t *testing.T) {
	r := runner(t, filepath.Join(t.TempDir(), "absent"))
	_, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
	assert.ErrorContains(t, err, "ssh")
	left, _ := os.ReadDir(r.Dir)
	assert.Empty(t, left)
}

func TestSweepClearsWhatACrashLeft(t *testing.T) {
	r := runner(t, "")
	require.NoError(t, r.Sweep(), "nothing yet is no error")
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "run-1"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "run-1", "key"), []byte("k"), 0o600))
	require.NoError(t, r.Sweep())
	left, err := os.ReadDir(r.Dir)
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestTheRemoteLineRebuildsExactlyTheArgv(t *testing.T) {
	argv := []string{"printf", `%s|`, "", "a b", "it's", `"q"`, `$HOME`, "`id`", `\n\`, "*", "x;y", "new\nline", "--", "-e"}
	for _, sh := range []string{"sh", "bash", "dash"} {
		if _, err := exec.LookPath(sh); err != nil {
			continue
		}
		out, err := exec.Command(sh, "-c", remote(argv)).Output()
		require.NoError(t, err, sh)
		assert.Equal(t, strings.Join(argv[2:], "|")+"|", string(out), sh)
	}
}

// sshd is a throwaway sshd on a free loopback port, run as the test's own
// user, that accepts key only.
type sshd struct {
	port                  string
	hostLine, clientKey   string
	wrongHostLine, logged string
}

func startSSHD(t *testing.T) sshd {
	t.Helper()
	bin, err := exec.LookPath("sshd")
	if err != nil {
		if _, serr := os.Stat("/usr/sbin/sshd"); serr != nil {
			t.Skip("no sshd on this machine")
		}
		bin = "/usr/sbin/sshd"
	}
	dir := t.TempDir()
	keygen := func(name string) {
		require.NoError(t, exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, name)).Run())
	}
	keygen("host")
	keygen("other")
	keygen("client")
	pub, err := os.ReadFile(filepath.Join(dir, "client.pub"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "authorized_keys"), pub, 0o600))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
	require.NoError(t, l.Close())
	cfg := fmt.Sprintf("Port %s\nListenAddress 127.0.0.1\nHostKey %s/host\nAuthorizedKeysFile %s/authorized_keys\nPidFile %s/pid\nStrictModes no\nUsePAM no\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nPubkeyAuthentication yes\n", port, dir, dir, dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sshd_config"), []byte(cfg), 0o600))
	cmd := exec.Command(bin, "-D", "-e", "-f", filepath.Join(dir, "sshd_config"))
	log, err := os.Create(filepath.Join(dir, "log"))
	require.NoError(t, err)
	cmd.Stdout, cmd.Stderr = log, log
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	require.Eventually(t, func() bool {
		c, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	}, 5*time.Second, 20*time.Millisecond)
	line := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name+".pub"))
		require.NoError(t, err)
		f := strings.Fields(string(b))
		return fmt.Sprintf("web1 %s %s", f[0], f[1])
	}
	key, err := os.ReadFile(filepath.Join(dir, "client"))
	require.NoError(t, err)
	return sshd{port: port, hostLine: line("host"), wrongHostLine: line("other"), clientKey: string(key), logged: filepath.Join(dir, "log")}
}

func me(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("id", "-un").Output()
	require.NoError(t, err)
	return strings.TrimSpace(string(out))
}

func TestARealConnectionRunsExactlyTheCheckedArgv(t *testing.T) {
	d := startSSHD(t)
	r := &Runner{Dir: filepath.Join(t.TempDir(), "exec"), Resolve: func(string) ([]byte, error) { return []byte(d.clientKey), nil }}
	tgt := Target{Host: "web1", Address: "127.0.0.1", User: me(t), Port: d.port, KnownHosts: d.hostLine, Key: "k"}
	argv := []string{"printf", `%s|`, "a b", "it's", `$HOME`, "`id`", "*", "x;y", `\`}
	res, err := r.Run(context.Background(), Run{Target: tgt, Argv: argv})
	require.NoError(t, err)
	require.Nil(t, res.Failure, string(res.Stderr))
	assert.Equal(t, 0, res.Exit, string(res.Stderr))
	assert.Equal(t, strings.Join(argv[2:], "|")+"|", string(res.Stdout), "the remote shell rebuilt the argv, expanding and splitting nothing")

	res, err = r.Run(context.Background(), Run{Target: tgt, Argv: []string{"sh", "-s"}, Stdin: []byte("echo from-stdin\n")})
	require.NoError(t, err)
	assert.Equal(t, "from-stdin\n", string(res.Stdout))

	left, _ := os.ReadDir(r.Dir)
	assert.Empty(t, left, "the key is gone")
}

func TestARealConnectionToAHostWhoseKeyIsNotPinnedFails(t *testing.T) {
	d := startSSHD(t)
	r := &Runner{Dir: filepath.Join(t.TempDir(), "exec"), Resolve: func(string) ([]byte, error) { return []byte(d.clientKey), nil }}
	res, err := r.Run(context.Background(), Run{Target: Target{Host: "web1", Address: "127.0.0.1", User: me(t), Port: d.port, KnownHosts: d.wrongHostLine, Key: "k"}, Argv: []string{"touch", "/tmp/should-not-run"}})
	require.NoError(t, err, "the run started; ssh refused the host")
	assert.Equal(t, 255, res.Exit)
	assert.Contains(t, string(res.Stderr), "Host key verification failed")
	log, _ := os.ReadFile(d.logged)
	assert.NotContains(t, string(log), "Accepted publickey", "never authenticated to a host whose key does not match")
}

func TestFailureIsAnError(t *testing.T) {
	var err error = &Failure{Class: ClassTimeout, Detail: "the run passed 1s"}
	assert.Equal(t, "timeout: the run passed 1s", err.Error())
	var f *Failure
	assert.True(t, errors.As(err, &f))
}

func TestTheRunDirectoryIsNarrowedToTheNodeUser(t *testing.T) {
	r := runner(t, fakeSSH(t, "true"))
	require.NoError(t, os.MkdirAll(r.Dir, 0o755))
	require.NoError(t, os.Chmod(r.Dir, 0o755))
	_, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
	require.NoError(t, err)
	st, err := os.Stat(r.Dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), st.Mode().Perm())
}

func TestAGivenPortIsUsed(t *testing.T) {
	ssh := fakeSSH(t, `for a in "$@"; do printf '%s\n' "$a"; done`)
	tgt := target()
	tgt.Port = "2222"
	res, err := runner(t, ssh).Run(context.Background(), Run{Target: tgt, Argv: []string{"x"}})
	require.NoError(t, err)
	assert.Equal(t, "2222", optionValue(strings.Split(string(res.Stdout), "\n"), "Port"))
}

func TestARunConnectsToTheCheckedAddressAndChecksTheKeyUnderTheName(t *testing.T) {
	ssh := fakeSSH(t, `for a in "$@"; do printf '%s\n' "$a"; done`)
	tgt := target()
	tgt.Address = "10.0.0.7"
	res, err := runner(t, ssh).Run(context.Background(), Run{Target: tgt, Argv: []string{"x"}})
	require.NoError(t, err)
	args := strings.Split(strings.TrimSuffix(string(res.Stdout), "\n"), "\n")
	assert.Equal(t, []string{"-T", "--", "10.0.0.7", "'x'"}, args[len(args)-4:])
	assert.Equal(t, "web1", optionValue(args, "HostKeyAlias"))

	tgt.Address = "web1.example"
	_, err = runner(t, ssh).Run(context.Background(), Run{Target: tgt, Argv: []string{"x"}})
	assert.ErrorContains(t, err, "not an IP address", "a name could resolve again elsewhere")
}

func TestARealConnectionChecksTheKeyUnderTheHostsNameWhateverTheAddress(t *testing.T) {
	d := startSSHD(t)
	r := &Runner{Dir: filepath.Join(t.TempDir(), "exec"), Resolve: func(string) ([]byte, error) { return []byte(d.clientKey), nil }}
	tgt := Target{Host: "web2", Address: "127.0.0.1", User: me(t), Port: d.port, KnownHosts: d.hostLine, Key: "k"}
	res, err := r.Run(context.Background(), Run{Target: tgt, Argv: []string{"true"}})
	require.NoError(t, err)
	assert.Equal(t, 255, res.Exit, "the key is pinned for web1, not web2, though the address is the same")
	assert.Contains(t, string(res.Stderr), "Host key verification failed")
}

func TestEachRunTakesTheCapsInEffectAsItStarts(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "go")
	ssh := fakeSSH(t, "while [ ! -e "+gate+" ]; do sleep 0.02; done; echo 0123456789")
	r := runner(t, ssh)
	r.Concurrent = 5
	caps := Caps{Concurrent: 1}
	var mu sync.Mutex
	r.Live = func() Caps { mu.Lock(); defer mu.Unlock(); return caps }
	set := func(c Caps) { mu.Lock(); caps = c; mu.Unlock() }

	first := make(chan Result)
	go func() {
		res, _ := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
		first <- res
	}()
	require.Eventually(t, func() bool { return r.underWay() == 1 }, 2*time.Second, 10*time.Millisecond)
	res, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
	require.NoError(t, err)
	require.NotNil(t, res.Failure, "the live cap of one, not the runner's five")
	assert.Equal(t, ClassBusy, res.Failure.Class)

	set(Caps{Concurrent: 2, MaxOutput: 4})
	second := make(chan Result)
	go func() {
		res, _ := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
		second <- res
	}()
	require.Eventually(t, func() bool { return r.underWay() == 2 }, 2*time.Second, 10*time.Millisecond, "a raised cap lets one more start")
	set(Caps{Concurrent: 1})
	require.NoError(t, os.WriteFile(gate, nil, 0o600))
	assert.Nil(t, (<-first).Failure, "a run keeps the caps it started with")
	got := <-second
	require.NotNil(t, got.Failure, "the second run started under an output cap of 4")
	assert.Equal(t, ClassOutput, got.Failure.Class)
	assert.Equal(t, 0, r.underWay())
}

func TestARunIsTimedByTheCapInEffect(t *testing.T) {
	r := runner(t, fakeSSH(t, "sleep 5"))
	r.Timeout = time.Hour
	r.Live = func() Caps { return Caps{Timeout: 50 * time.Millisecond} }
	res, err := r.Run(context.Background(), Run{Target: target(), Argv: []string{"x"}})
	require.NoError(t, err)
	require.NotNil(t, res.Failure)
	assert.Equal(t, ClassTimeout, res.Failure.Class)
}
