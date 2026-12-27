package update

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	h, env := TakeHandoff([]string{"A=1", HandoffEnv + "=elsewhere", "B=2"})
	assert.Nil(t, h, "only the descriptors a supervisor hands over are taken")
	assert.Equal(t, []string{"A=1", "B=2"}, env)
	h.Serving(t.Context()) // a start no supervisor made says nothing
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
	for _, kv := range env {
		if strings.HasPrefix(kv, HandoffEnv+"=") {
			os.Exit(4)
		}
	}
	h.Serving(t.Context())
	_ = os.WriteFile(out, []byte("released"), 0o600)
	os.Exit(0)
}

func TestABuildTakesItsHandoffFromTheSupervisor(t *testing.T) {
	out := filepath.Join(t.TempDir(), "released")
	s := &Supervisor{Args: []string{"-test.run=^TestHelperBuild$"}, Env: append(os.Environ(), "PAO_TEST_HELPER_BUILD="+out), ReadyWithin: 10 * time.Second}
	t.Cleanup(s.Stop)
	require.NoError(t, s.Restart(t.Context(), os.Args[0]))
	require.True(t, s.Running())
	time.Sleep(100 * time.Millisecond)
	assert.NoFileExists(t, out, "waits to be released")
	assert.Equal(t, 0, s.Supervise(make(chan os.Signal)), "released, it goes on and its status is returned")
	assert.FileExists(t, out)
}
