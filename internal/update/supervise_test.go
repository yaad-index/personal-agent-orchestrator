package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/nodelog"
)

// Builds as scripts. Each upgrades the configuration as `config upgrade`, and
// runs the node as `run`, saying it serves on descriptor 3 and waiting on 4
// as a supervised build does.
const (
	// serves upgrades nothing, serves, and runs until stopped.
	serves = "#!/bin/sh\ncase \"$1\" in\nconfig) exit 0 ;;\nrun) echo serving >&3; cat <&4 >/dev/null; echo released >\"$2.released\"; exec sleep 300 ;;\nesac\n"
	// failsToServe accepts the configuration, then stops before it serves,
	// as a build that cannot open its listener does.
	failsToServe = "#!/bin/sh\ncase \"$1\" in\nconfig) exit 0 ;;\nrun) echo 'listen: address already in use' >&2; exit 1 ;;\nesac\n"
	// neverServes starts and never says it serves, as a build from before
	// supervised updates would.
	neverServes = "#!/bin/sh\ncase \"$1\" in\nconfig) exit 0 ;;\nrun) exec sleep 300 ;;\nesac\n"
	// migratesThenFails upgrades the configuration, then fails to start.
	migratesThenFails = "#!/bin/sh\ncase \"$1\" in\nconfig) echo 'upgraded: true' >>\"$3\" ;;\nrun) exit 1 ;;\nesac\n"
	// failsToMigrate cannot upgrade the configuration it is given.
	failsToMigrate = "#!/bin/sh\ncase \"$1\" in\nconfig) echo 'upgraded: half' >>\"$3\"; echo 'upgrade: unknown key' >&2; exit 1 ;;\nrun) exit 1 ;;\nesac\n"
)

// release serves a release whose binary for this platform is data.
func release(t *testing.T, data string) *http.Client {
	t.Helper()
	asset, err := assetName(tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip("platform has no release binary")
	}
	client := releaseClient()
	client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		body := data
		if strings.HasSuffix(req.URL.Path, "/SHA256SUMS") {
			body = fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(data)), asset)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	return client
}

// node is a node running the build serves, with its configuration.
func node(t *testing.T) (s *Supervisor, binary, conf string) {
	t.Helper()
	dir := t.TempDir()
	binary, conf = filepath.Join(dir, "pao"), filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(binary, []byte(serves), 0o755))
	require.NoError(t, os.WriteFile(conf, []byte("node: n1\n"), 0o600))
	s = &Supervisor{Args: []string{"run", conf}, Env: os.Environ(), Config: conf, ReadyWithin: 5 * time.Second}
	t.Cleanup(s.Stop)
	return s, binary, conf
}

func TestABuildThatServesIsKeptAndReleasedToReport(t *testing.T) {
	s, binary, conf := node(t)
	newBuild := serves + "# new\n"
	require.NoError(t, install(t.Context(), release(t, newBuild), tag, binary, s))
	assert.Equal(t, newBuild, read(t, binary))
	assert.NoDirExists(t, binary+".update", "the backup goes once the build serves")
	require.True(t, s.Running())
	assert.NoFileExists(t, conf+".released", "it does not report before the outcome is recorded")

	s.Release()
	require.Eventually(t, func() bool { _, err := os.Stat(conf + ".released"); return err == nil }, 5*time.Second, 10*time.Millisecond)

	sigs := make(chan os.Signal, 1)
	sigs <- syscall.SIGTERM
	assert.NotEqual(t, 0, s.Supervise(sigs), "a signal is passed on and the build's exit status returned")
}

func TestABuildThatAcceptsTheConfigurationButFailsBeforeServingIsRolledBack(t *testing.T) {
	for name, build := range map[string]string{"stops": failsToServe, "never says it serves": neverServes} {
		t.Run(name, func(t *testing.T) {
			s, binary, conf := node(t)
			if build == neverServes {
				s.ReadyWithin = 300 * time.Millisecond
			}
			err := install(t.Context(), release(t, build), tag, binary, s)
			require.Error(t, err)
			assert.ErrorContains(t, err, "rolled back update")
			assert.ErrorContains(t, err, "serve")
			assert.Equal(t, serves, read(t, binary), "the previous build is back")
			assert.NoDirExists(t, binary+".update")
			assert.Equal(t, "node: n1\n", read(t, conf))
			assert.True(t, s.Running(), "the previous build serves in its place")
		})
	}
}

func TestAFailedStartAfterAMigrationPutsBackTheConfigurationAndTheBuild(t *testing.T) {
	for name, build := range map[string]string{"start fails": migratesThenFails, "migration fails": failsToMigrate} {
		t.Run(name, func(t *testing.T) {
			s, binary, conf := node(t)
			err := install(t.Context(), release(t, build), tag, binary, s)
			require.ErrorContains(t, err, "rolled back update")
			assert.Equal(t, serves, read(t, binary))
			assert.Equal(t, "node: n1\n", read(t, conf), "the configuration is as it was")
			assert.True(t, s.Running())
		})
	}
}

func TestAMigrationIsKeptWithABuildThatServes(t *testing.T) {
	s, binary, conf := node(t)
	build := strings.Replace(serves, "config) exit 0 ;;", "config) echo 'upgraded: true' >>\"$3\" ;;", 1)
	require.NoError(t, install(t.Context(), release(t, build), tag, binary, s))
	assert.Equal(t, "node: n1\nupgraded: true\n", read(t, conf))
}

func TestHandoffIsTakenOnceAndLeftOutOfTheEnvironment(t *testing.T) {
	h, env := TakeHandoff([]string{"A=1", HandoffEnv + "=elsewhere", SupervisorEnv + "=" + installsStaged, "B=2"})
	assert.Nil(t, h, "only the descriptors a supervisor hands over are taken")
	assert.Equal(t, []string{"A=1", "B=2"}, env)
	h.Serving(t.Context()) // a start no supervisor made says nothing
	assert.True(t, h.InstallsStaged(), "a start no supervisor made installs what it stages itself")
}

// TestHelperBuild is a build in Go for the supervisor to start: it takes its
// handoff, says it serves, and notes when it was released to report.
func TestHelperBuild(t *testing.T) {
	out := os.Getenv("PAO_TEST_HELPER_BUILD")
	if out == "" {
		return
	}
	h, env := TakeHandoff(os.Environ())
	if h == nil {
		os.Exit(3)
	}
	h.UpdateAt(os.Getenv("PAO_TEST_HELPER_RECORD"))
	for _, kv := range env {
		if strings.HasPrefix(kv, HandoffEnv+"=") || strings.HasPrefix(kv, SupervisorEnv+"=") {
			os.Exit(4)
		}
	}
	if says := os.Getenv("PAO_TEST_HELPER_STAGED"); says != "" {
		_ = os.WriteFile(says, []byte(fmt.Sprint(h.InstallsStaged())), 0o600)
	}
	h.Serving(t.Context())
	_ = os.WriteFile(out, []byte("released"), 0o600)
	os.Exit(0)
}

func TestABuildTakesItsHandoffFromTheSupervisor(t *testing.T) {
	out := filepath.Join(t.TempDir(), "released")
	record := filepath.Join(t.TempDir(), "state", "node-update.json")
	s := &Supervisor{Args: []string{"-test.run=^TestHelperBuild$"}, Env: append(os.Environ(), "PAO_TEST_HELPER_BUILD="+out, "PAO_TEST_HELPER_RECORD="+record), ReadyWithin: 10 * time.Second, Record: "elsewhere"}
	t.Cleanup(s.Stop)
	require.NoError(t, s.Restart(t.Context(), os.Args[0]))
	require.True(t, s.Running())
	assert.Equal(t, record, s.Record, "the build names where it keeps an update it hands back")
	assert.Equal(t, record, s.UpdateRecord(), "and that is where it reads an update's outcome")
	time.Sleep(100 * time.Millisecond)
	assert.NoFileExists(t, out, "waits to be released")
	assert.Equal(t, 0, s.Supervise(make(chan os.Signal)), "released, it goes on and its status is returned")
	assert.FileExists(t, out)
}

func TestABuildHearsItsSupervisorInstallsWhatItStages(t *testing.T) {
	out := filepath.Join(t.TempDir(), "released")
	says := filepath.Join(t.TempDir(), "staged")
	s := &Supervisor{Args: []string{"-test.run=^TestHelperBuild$"}, Env: append(os.Environ(), "PAO_TEST_HELPER_BUILD="+out, "PAO_TEST_HELPER_STAGED="+says), ReadyWithin: 10 * time.Second}
	t.Cleanup(s.Stop)
	require.NoError(t, s.Restart(t.Context(), os.Args[0]))
	assert.Equal(t, 0, s.Supervise(make(chan os.Signal)))
	b, err := os.ReadFile(says)
	require.NoError(t, err)
	assert.Equal(t, "true", string(b))
}

func TestABuildUnderAnEarlierSupervisorHearsItWouldNotInstallWhatItStages(t *testing.T) {
	// A supervisor from a release before #952 hands over the descriptors
	// only, as this does, and says nothing of staged releases.
	out := filepath.Join(t.TempDir(), "released")
	says := filepath.Join(t.TempDir(), "staged")
	readyR, readyW, err := os.Pipe()
	require.NoError(t, err)
	proceedR, proceedW, err := os.Pipe()
	require.NoError(t, err)
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperBuild$")
	cmd.Env = append(os.Environ(), "PAO_TEST_HELPER_BUILD="+out, "PAO_TEST_HELPER_STAGED="+says, HandoffEnv+"="+handoffFDs)
	cmd.ExtraFiles = []*os.File{readyW, proceedR}
	require.NoError(t, cmd.Start())
	_ = readyW.Close()
	_ = proceedR.Close()
	line, err := bufio.NewReader(readyR).ReadString('\n')
	require.NoError(t, err)
	assert.Equal(t, servingLine+"\n", line)
	_ = readyR.Close()
	_ = proceedW.Close()
	require.NoError(t, cmd.Wait())
	b, err := os.ReadFile(says)
	require.NoError(t, err)
	assert.Equal(t, "false", string(b))
}

func TestASymlinkedConfigurationStaysALinkThroughARollback(t *testing.T) {
	for name, build := range map[string]string{"nothing migrated": failsToServe, "migrated, then failed": migratesThenFails} {
		t.Run(name, func(t *testing.T) {
			s, binary, conf := node(t)
			target := filepath.Join(t.TempDir(), "real.yaml")
			require.NoError(t, os.Rename(conf, target))
			require.NoError(t, os.Symlink(target, conf))

			err := install(t.Context(), release(t, build), tag, binary, s)
			require.ErrorContains(t, err, "rolled back update")
			got, err := os.Readlink(conf)
			require.NoError(t, err, "the configuration is still a link")
			assert.Equal(t, target, got)
			assert.Equal(t, "node: n1\n", read(t, target), "the file it points to is as it was")
			assert.True(t, s.Running())
		})
	}
}

// updatesTwice serves, and its first two runs stop to hand an update to the
// supervisor, as a node an agent updates twice does. Each run notes its
// process in "$2.pids".
const updatesTwice = "#!/bin/sh\ncase \"$1\" in\nconfig) exit 0 ;;\nrun) echo serving >&3; cat <&4 >/dev/null; echo $$ >>\"$2.pids\"; [ $(wc -l <\"$2.pids\") -le 2 ] && exit 99; exec sleep 300 ;;\nesac\n"

func TestConsecutiveUpdatesKeepOneSupervisorAndAStopReachesTheNode(t *testing.T) {
	dir := t.TempDir()
	old := slog.Default()
	slog.SetDefault(nodelog.New(dir, io.Discard))
	t.Cleanup(func() { slog.SetDefault(old) })
	s, binary, conf := node(t)
	require.NoError(t, os.WriteFile(binary, []byte(updatesTwice), 0o755))
	require.NoError(t, s.Restart(t.Context(), binary))

	var installs atomic.Int32
	sigs := make(chan os.Signal, 1)
	code := make(chan int, 1)
	go func() {
		code <- s.Serve(sigs, binary, func(ctx context.Context, _ string) {
			build := updatesTwice + fmt.Sprintf("# build %d\n", installs.Add(1))
			assert.NoError(t, install(ctx, release(t, build), tag, binary, s))
		})
	}()
	pids := func() []string { return strings.Fields(readOr(conf + ".pids")) }
	require.Eventually(t, func() bool { return len(pids()) == 3 }, 10*time.Second, 10*time.Millisecond)
	assert.Equal(t, int32(2), installs.Load())
	for _, pid := range pids()[:2] {
		assert.False(t, alive(t, pid), "a build that handed back its update is gone, not left supervising")
	}
	active := pids()[2]
	require.True(t, alive(t, active))

	sigs <- syscall.SIGTERM
	select {
	case <-code:
	case <-time.After(10 * time.Second):
		t.Fatal("the supervisor did not stop")
	}
	assert.False(t, alive(t, active), "the stop reached the node that serves")
	events, err := nodelog.Read(dir, nodelog.Filter{Text: "supervisor "})
	require.NoError(t, err)
	lines := strings.Join(events.Lines, "\n")
	assert.Equal(t, 3, strings.Count(lines, "supervisor starting node"))
	assert.Equal(t, 2, strings.Count(lines, "supervisor installing update"))
	assert.Equal(t, 3, strings.Count(lines, "supervisor observed node stop"))
}

func TestARestartIsHandedToTheSupervisor(t *testing.T) {
	s, binary, conf := node(t)
	restartsOnce := strings.Replace(updatesTwice, "-le 2 ] && exit 99", "-le 1 ] && exit 98", 1)
	require.NoError(t, os.WriteFile(binary, []byte(restartsOnce), 0o755))
	require.NoError(t, s.Restart(t.Context(), binary))
	sigs := make(chan os.Signal, 1)
	code := make(chan int, 1)
	go func() {
		code <- s.Serve(sigs, binary, func(context.Context, string) { t.Error("a restart installs nothing") })
	}()
	require.Eventually(t, func() bool { return len(strings.Fields(readOr(conf+".pids"))) == 2 }, 10*time.Second, 10*time.Millisecond)
	sigs <- syscall.SIGTERM
	select {
	case <-code:
	case <-time.After(10 * time.Second):
		t.Fatal("the supervisor did not stop")
	}
}

// stopsWithAHandoff serves, and when asked to stop, stops with the status in
// its third argument, as a node already handing back a restart or an update
// as the stop comes does.
const stopsWithAHandoff = "#!/bin/sh\ncase \"$1\" in\nconfig) exit 0 ;;\nrun) echo serving >&3; cat <&4 >/dev/null; echo $$ >>\"$2.pids\"; sleep 300 & trap \"kill $!; exit $3\" TERM; wait ;;\nesac\n"

func TestAStopIsNotUndoneByARestartOrUpdateHandedBackAsItCame(t *testing.T) {
	for name, status := range map[string]int{"restart": ExitRestart, "update": ExitUpdate} {
		t.Run(name, func(t *testing.T) {
			s, binary, conf := node(t)
			s.Args = append(s.Args, fmt.Sprint(status))
			require.NoError(t, os.WriteFile(binary, []byte(stopsWithAHandoff), 0o755))
			require.NoError(t, s.Restart(t.Context(), binary))

			sigs := make(chan os.Signal, 1)
			code := make(chan int, 1)
			go func() {
				code <- s.Serve(sigs, binary, func(context.Context, string) { t.Error("nothing is installed after a stop") })
			}()
			require.Eventually(t, func() bool { return len(strings.Fields(readOr(conf+".pids"))) == 1 }, 5*time.Second, 10*time.Millisecond)
			sigs <- syscall.SIGTERM
			select {
			case c := <-code:
				assert.Equal(t, 0, c)
			case <-time.After(10 * time.Second):
				t.Fatal("the supervisor did not stop")
			}
			assert.False(t, s.Running(), "no build is started after a stop")
			assert.Len(t, strings.Fields(readOr(conf+".pids")), 1)
		})
	}
}

// namesItsRecord serves, saying where it keeps its update (in its own state
// directory, "$2.state"), and hands back an update on its first run.
const namesItsRecord = "#!/bin/sh\ncase \"$1\" in\nconfig) exit 0 ;;\nrun) echo \"serving $2.state/node-update.json\" >&3; cat <&4 >/dev/null; echo $$ >>\"$2.pids\"; [ $(wc -l <\"$2.pids\") -le 1 ] && exit 99; exec sleep 300 ;;\nesac\n"

func TestAnUpdateIsReadWhereTheBuildThatHandedItBackKeepsIt(t *testing.T) {
	s, binary, conf := node(t)
	s.Record = filepath.Join(t.TempDir(), "node-update.json") // the state directory the supervisor started with
	require.NoError(t, os.WriteFile(binary, []byte(namesItsRecord), 0o755))
	require.NoError(t, s.Restart(t.Context(), binary))

	records := make(chan string, 1)
	sigs := make(chan os.Signal, 1)
	code := make(chan int, 1)
	go func() {
		code <- s.Serve(sigs, binary, func(_ context.Context, record string) { records <- record })
	}()
	select {
	case got := <-records:
		assert.Equal(t, conf+".state/node-update.json", got)
	case <-time.After(10 * time.Second):
		t.Fatal("the update was not installed")
	}
	require.Eventually(t, func() bool { return len(strings.Fields(readOr(conf+".pids"))) == 2 }, 10*time.Second, 10*time.Millisecond)
	sigs <- syscall.SIGTERM
	select {
	case <-code:
	case <-time.After(10 * time.Second):
		t.Fatal("the supervisor did not stop")
	}
}

func readOr(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

// alive says whether process pid exists.
func alive(t *testing.T, pid string) bool {
	t.Helper()
	var n int
	_, err := fmt.Sscan(pid, &n)
	require.NoError(t, err)
	return syscall.Kill(n, 0) == nil
}
