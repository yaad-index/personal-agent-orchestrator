package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Script builds: each stands in for a pao build run as `<binary> run <cfg>`
// under a Supervisor, saying it serves on descriptor 3 and waiting on 4, and
// upgrading nothing as `<binary> config upgrade <cfg>`.
const (
	oldBuild = "#!/bin/sh\n# old\n[ \"$1\" = config ] && exit 0\necho serving >&3\nexec 3>&-\ncat <&4 >/dev/null\nexit 0\n"
	newBuild = "#!/bin/sh\n# new\n[ \"$1\" = config ] && exit 0\necho serving >&3\nexec 3>&-\ncat <&4 >/dev/null\nexit 0\n"
	// crashes on boot, before it serves
	crashBuild = "#!/bin/sh\n# crash\n[ \"$1\" = config ] && exit 0\necho 'listen: address in use' >&2\nexit 3\n"
	// starts but never says it serves
	hangBuild = "#!/bin/sh\n# hang\n[ \"$1\" = config ] && exit 0\nexec sleep 30\n"
)

// releaseOf serves releaseTag's SHA256SUMS (with sums for want) and its asset
// (with body), so a body other than want fails the checksum.
func releaseOf(t *testing.T, want, body string) *http.Client {
	t.Helper()
	asset, err := assetName(tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip("platform has no release binary")
	}
	client := releaseClient()
	client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var out string
		switch req.URL.String() {
		case releases + tag + "/SHA256SUMS":
			out = fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(want)), asset)
		case releases + tag + "/" + asset:
			out = body
		default:
			return nil, fmt.Errorf("unexpected URL %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(out))}, nil
	})
	return client
}

// installed is a node's build at an absolute path, running build.
func installed(t *testing.T, build string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "pao")
	require.NoError(t, os.WriteFile(binary, []byte(build), 0o750))
	require.NoError(t, os.Chmod(binary, 0o750))
	return binary
}

func passCheck(context.Context, string) error { return nil }

func TestStageChecksumFailureKeepsTheRunningBuild(t *testing.T) {
	binary := installed(t, oldBuild)
	checked := false
	check := func(context.Context, string) error { checked = true; return nil }
	_, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild+"tampered"), tag, binary, check, Report{})
	require.ErrorIs(t, err, ErrChecksum)
	assert.False(t, checked, "a build that fails its checksum is never run")
	assert.Equal(t, oldBuild, read(t, binary))
	assert.NoDirExists(t, binary+".update")
	staged, err := StagedAt(binary)
	require.NoError(t, err)
	assert.Nil(t, staged)
}

func TestStageConfigCheckFailureKeepsTheRunningBuild(t *testing.T) {
	binary := installed(t, oldBuild)
	var ran string
	check := func(_ context.Context, candidate string) error {
		ran = read(t, candidate)
		assert.Equal(t, oldBuild, read(t, binary), "checked before the swap")
		return errors.New("unknown field self_update")
	}
	_, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, check, Report{})
	require.ErrorIs(t, err, ErrConfigCheck)
	assert.ErrorContains(t, err, "unknown field")
	assert.Equal(t, newBuild, ran, "the check runs the downloaded build")
	assert.Equal(t, oldBuild, read(t, binary))
	assert.NoDirExists(t, binary+".update")
}

func TestStagedReleaseCanBeResumedByAnotherProcess(t *testing.T) {
	binary := installed(t, oldBuild)
	_, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
	require.NoError(t, err)
	staged, err := StagedAt(binary)
	require.NoError(t, err)
	require.NotNil(t, staged)
	assert.Equal(t, tag, staged.Tag)
	assert.Equal(t, oldBuild, read(t, binary), "staging does not swap")
	_, err = stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
	assert.ErrorIs(t, err, os.ErrExist, "one transaction at a time")
	require.NoError(t, staged.Discard())
	assert.NoDirExists(t, binary+".update")
}

func TestRecoverUndoesAnInterruptedSwap(t *testing.T) {
	binary := installed(t, oldBuild)
	staged, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
	require.NoError(t, err)
	dir := staged.dir()
	// What Commit leaves when its process is killed after the swap.
	require.NoError(t, os.Link(binary, filepath.Join(dir, previousName)))
	require.NoError(t, writeStage(dir, stage{Tag: tag, Swapped: true}))
	require.NoError(t, os.Rename(filepath.Join(dir, stagedName), binary))
	require.Equal(t, newBuild, read(t, binary))
	_, err = StagedAt(binary)
	assert.Error(t, err, "an interrupted swap is not resumed as a staged release")

	recovered, err := Recover(binary)
	require.NoError(t, err)
	assert.Equal(t, tag, recovered)
	assert.Equal(t, oldBuild, read(t, binary))
	assert.NoDirExists(t, dir)
}

func TestRecoverDropsAReleaseNeverSwappedIn(t *testing.T) {
	binary := installed(t, oldBuild)
	_, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
	require.NoError(t, err)
	recovered, err := Recover(binary)
	require.NoError(t, err)
	assert.Empty(t, recovered)
	assert.Equal(t, oldBuild, read(t, binary))
	assert.NoDirExists(t, binary+".update")
}

func TestRecoverLeavesAnUnknownStagingDirectory(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, dir string){
		"empty": func(t *testing.T, dir string) {},
		"a stage but no mark": func(t *testing.T, dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, stateName), []byte(`{}`), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "notes"), []byte("keep"), 0o600))
		},
		"a release stage but no mark": func(t *testing.T, dir string) {
			require.NoError(t, writeStage(dir, stage{Tag: tag, Swapped: true}))
			require.NoError(t, os.WriteFile(filepath.Join(dir, previousName), []byte("keep"), 0o600))
		},
		"a foreign mark": func(t *testing.T, dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, ownerName), []byte("someone else"), 0o600))
			require.NoError(t, writeStage(dir, stage{Tag: tag}))
		},
		"the mark but no release tag": func(t *testing.T, dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, ownerName), []byte(ownerMark), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, stateName), []byte(`{}`), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "notes"), []byte("keep"), 0o600))
		},
		"the mark and a swap naming no release": func(t *testing.T, dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, ownerName), []byte(ownerMark), 0o600))
			require.NoError(t, writeStage(dir, stage{Tag: "../elsewhere", Swapped: true}))
			require.NoError(t, os.WriteFile(filepath.Join(dir, previousName), []byte("keep"), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			binary := installed(t, oldBuild)
			dir := binary + ".update"
			require.NoError(t, os.Mkdir(dir, 0o700))
			setup(t, dir)
			before := listing(t, dir)

			_, err := Recover(binary)
			require.Error(t, err)
			_, err = StagedAt(binary)
			require.Error(t, err)
			assert.Equal(t, before, listing(t, dir), "nothing in an unrecognised directory is renamed or removed")
			assert.Equal(t, oldBuild, read(t, binary))
		})
	}
}

func TestRecoverLeavesALinkInPlaceOfTheStagingDirectory(t *testing.T) {
	binary := installed(t, oldBuild)
	elsewhere := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(elsewhere, ownerName), []byte(ownerMark), 0o600))
	require.NoError(t, writeStage(elsewhere, stage{Tag: tag}))
	require.NoError(t, os.Symlink(elsewhere, binary+".update"))
	before := listing(t, elsewhere)

	_, err := Recover(binary)
	require.Error(t, err)
	assert.Equal(t, before, listing(t, elsewhere))
	_, err = os.Lstat(binary + ".update")
	assert.NoError(t, err)
}

// listing returns each file under dir with its contents.
func listing(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		require.NoError(t, err)
		got[e.Name()] = string(b)
	}
	return got
}

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"pao-v0.35.0", "pao-v0.34.1", true},
		{"pao-v0.34.10", "pao-v0.34.9", true},
		{"pao-v1.0.0", "pao-v0.99.99", true},
		{"pao-v0.34.1", "pao-v0.34.1", false},
		{"pao-v0.34.0", "pao-v0.34.1", false},
	} {
		got, err := Newer(tc.a, tc.b)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got, "%s > %s", tc.a, tc.b)
	}
	_, err := Newer("pao-v1.0.0", "devel")
	assert.Error(t, err)
}

// auto is an Auto on a node running running, whose latest release is latest,
// counting the stages it starts.
func auto(t *testing.T, running, latest, pin string, stageErr error) (*Auto, *[]string, *[]string) {
	t.Helper()
	var staged, told []string
	a := &Auto{
		Running:  running,
		Pin:      pin,
		Every:    time.Hour,
		Binary:   "/opt/pao",
		StateDir: t.TempDir(),
		Latest:   func(context.Context) (string, error) { return latest, nil },
		Stage: func(_ context.Context, tag, binary string, _ Vet, _ Report) (*Staged, error) {
			staged = append(staged, tag)
			if stageErr != nil {
				return nil, stageErr
			}
			return &Staged{Tag: tag, Binary: binary}, nil
		},
		Notify: func(_ context.Context, text string) { told = append(told, text) },
	}
	return a, &staged, &told
}

func TestAutoStagesANewerRelease(t *testing.T) {
	a, staged, _ := auto(t, "pao-v0.34.1", "pao-v0.35.0", "", nil)
	s, err := a.Once(t.Context())
	require.NoError(t, err)
	require.NotNil(t, s)
	assert.Equal(t, "pao-v0.35.0", s.Tag)
	assert.Equal(t, []string{"pao-v0.35.0"}, *staged)
}

func TestAutoHoldsWhereItShould(t *testing.T) {
	for name, tc := range map[string]struct{ running, latest, pin string }{
		"up to date":          {"pao-v0.35.0", "pao-v0.35.0", ""},
		"ahead of latest":     {"pao-v0.36.0", "pao-v0.35.0", ""},
		"at the pin":          {"pao-v0.35.0", "pao-v0.40.0", "pao-v0.35.0"},
		"pin below what runs": {"pao-v0.36.0", "pao-v0.40.0", "pao-v0.35.0"},
	} {
		t.Run(name, func(t *testing.T) {
			a, staged, _ := auto(t, tc.running, tc.latest, tc.pin, nil)
			s, err := a.Once(t.Context())
			require.NoError(t, err)
			assert.Nil(t, s)
			assert.Empty(t, *staged)
		})
	}
}

func TestAutoMovesToAPinNotPastIt(t *testing.T) {
	a, staged, _ := auto(t, "pao-v0.34.1", "pao-v0.40.0", "pao-v0.35.0", nil)
	s, err := a.Once(t.Context())
	require.NoError(t, err)
	require.NotNil(t, s)
	assert.Equal(t, []string{"pao-v0.35.0"}, *staged)
}

func TestAutoRecordsAFailedReleaseAndSkipsIt(t *testing.T) {
	for name, failure := range map[string]error{
		"checksum":     fmt.Errorf("%w for pao_0.35.0_linux_amd64", ErrChecksum),
		"config check": fmt.Errorf("%w: exit status 1", ErrConfigCheck),
	} {
		t.Run(name, func(t *testing.T) {
			a, staged, told := auto(t, "pao-v0.34.1", "pao-v0.35.0", "", failure)
			_, err := a.Once(t.Context())
			require.ErrorIs(t, err, failure)
			require.Len(t, *told, 1)
			assert.Contains(t, (*told)[0], "did not update itself from pao-v0.34.1 to pao-v0.35.0")
			rec, err := ReadRecord(a.StateDir)
			require.NoError(t, err)
			assert.Equal(t, []string{"pao-v0.35.0"}, rec.Failed)
			assert.True(t, rec.Reported, "told already, not again on the next start")

			s, err := a.Once(t.Context())
			require.NoError(t, err)
			assert.Nil(t, s)
			assert.Len(t, *staged, 1, "a failed release is not tried again")
		})
	}
}

func TestAutoPinRetriesAFailedReleaseOnce(t *testing.T) {
	failure := fmt.Errorf("%w for pao_0.35.0_linux_amd64", ErrChecksum)
	a, staged, _ := auto(t, "pao-v0.34.1", "pao-v0.35.0", "", failure)
	_, err := a.Once(t.Context())
	require.ErrorIs(t, err, failure)

	a.Pin = "pao-v0.35.0"
	_, err = a.Once(t.Context())
	require.ErrorIs(t, err, failure)
	assert.Len(t, *staged, 2, "the pin tries the failed release once more")
	rec, err := ReadRecord(a.StateDir)
	require.NoError(t, err)
	assert.Equal(t, []string{"pao-v0.35.0"}, rec.Failed, "failing again records it again")

	s, err := a.Once(t.Context())
	require.NoError(t, err)
	assert.Nil(t, s)
	assert.Len(t, *staged, 2, "the same pin does not retry it on every look")

	a.Pin = ""
	_, _ = a.Once(t.Context())
	a.Pin = "pao-v0.35.0"
	_, _ = a.Once(t.Context())
	assert.Len(t, *staged, 3, "pinning it again after another pin tries it once more")
}

func TestAutoPinInEffectWhenItFailedDoesNotRetry(t *testing.T) {
	failure := fmt.Errorf("%w: exit status 1", ErrConfigCheck)
	a, staged, _ := auto(t, "pao-v0.34.1", "pao-v0.40.0", "pao-v0.35.0", failure)
	_, err := a.Once(t.Context())
	require.ErrorIs(t, err, failure)

	s, err := a.Once(t.Context())
	require.NoError(t, err)
	assert.Nil(t, s)
	// A restart: a new Auto with the same pin and the same record.
	b, _, _ := auto(t, "pao-v0.34.1", "pao-v0.40.0", "pao-v0.35.0", failure)
	b.StateDir, b.Stage = a.StateDir, a.Stage
	s, err = b.Once(t.Context())
	require.NoError(t, err)
	assert.Nil(t, s)
	assert.Len(t, *staged, 1, "an unchanged pin does not retry the release it failed under")
}

func TestAutoPinInEffectWhenItFailedToStartDoesNotRetry(t *testing.T) {
	a, staged, _ := auto(t, "pao-v0.34.1", "pao-v0.40.0", "pao-v0.35.0", nil)
	s, err := a.Once(t.Context())
	require.NoError(t, err)
	require.NotNil(t, s)
	// The supervisor records that the staged build failed to start.
	require.NoError(t, RecordOutcome(a.StateDir, Outcome{From: "pao-v0.34.1", To: "pao-v0.35.0", Reason: "it did not serve"}))
	rec, err := ReadRecord(a.StateDir)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"pao-v0.35.0": "pao-v0.35.0"}, rec.FailedPins)
	assert.Nil(t, rec.Attempt)

	s, err = a.Once(t.Context())
	require.NoError(t, err)
	assert.Nil(t, s)
	assert.Len(t, *staged, 1, "a pin in effect when the start failed does not repeat it")
}

func TestAutoPinRetryCanSucceed(t *testing.T) {
	a, staged, _ := auto(t, "pao-v0.34.1", "pao-v0.35.0", "pao-v0.35.0", nil)
	require.NoError(t, WriteRecord(a.StateDir, Record{Failed: []string{"pao-v0.35.0"}}))
	s, err := a.Once(t.Context())
	require.NoError(t, err)
	require.NotNil(t, s)
	assert.Equal(t, []string{"pao-v0.35.0"}, *staged)
	rec, err := ReadRecord(a.StateDir)
	require.NoError(t, err)
	assert.Empty(t, rec.Failed)
}

func TestAutoDoesNotRecordAFailureWhenStopped(t *testing.T) {
	a, staged, told := auto(t, "pao-v0.34.1", "pao-v0.35.0", "", nil)
	ctx, cancel := context.WithCancel(t.Context())
	a.Stage = func(ctx context.Context, tag, _ string, _ Vet, _ Report) (*Staged, error) {
		*staged = append(*staged, tag)
		cancel()
		return nil, fmt.Errorf("%w: %w", ErrConfigCheck, ctx.Err())
	}
	_, err := a.Once(ctx)
	require.Error(t, err)
	assert.Empty(t, *told)
	rec, err := ReadRecord(a.StateDir)
	require.NoError(t, err)
	assert.Empty(t, rec.Failed, "a stop is not the release failing")
	assert.Nil(t, rec.Last)
}

func TestAutoDropsAReleaseStagedButNeverInstalled(t *testing.T) {
	a, _, _ := auto(t, "pao-v0.34.1", "pao-v0.35.0", "", nil)
	a.Binary = installed(t, oldBuild)
	_, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, a.Binary, passCheck, Report{})
	require.NoError(t, err)
	_, err = a.Once(t.Context())
	require.NoError(t, err)
	assert.NoDirExists(t, a.Binary+".update")
}

func TestStageStoppedPartWayLeavesNothingInTheWay(t *testing.T) {
	binary := installed(t, oldBuild)
	// What a stop during the download leaves: a working directory with the
	// updater's mark, a partial build and no stage.
	left, err := makeWorking(binary)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(left, stagedName), []byte("partial"), 0o600))
	recovered, err := Recover(binary)
	require.NoError(t, err, "a stopped stage leaves no <binary>.update to refuse")
	assert.Empty(t, recovered)

	s, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
	require.NoError(t, err)
	assert.NoDirExists(t, left)
	assert.Equal(t, newBuild, read(t, filepath.Join(s.dir(), stagedName)))
	got, err := StagedAt(binary)
	require.NoError(t, err)
	require.NotNil(t, got)
}

func TestStageLeavesWhatItDidNotMake(t *testing.T) {
	binary := installed(t, oldBuild)
	notes := binary + ".update-working-notes"
	other := binary + ".update-working-7"
	require.NoError(t, os.WriteFile(notes, []byte("mine"), 0o600))
	require.NoError(t, os.Mkdir(other, 0o700))
	_, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
	require.NoError(t, err)
	assert.Equal(t, "mine", read(t, notes))
	assert.DirExists(t, other)
}

func TestStageLeavesAnUnknownWorkingDirectory(t *testing.T) {
	for name, tc := range map[string]struct {
		make func(path string) error
		kept string // what must survive, under the working path
	}{
		"directory without the mark": {func(p string) error {
			if err := os.Mkdir(p, 0o700); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(p, "notes"), []byte("mine"), 0o600)
		}, "/notes"},
		"directory with another mark": {func(p string) error {
			if err := os.Mkdir(p, 0o700); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(p, ownerName), []byte("someone else"), 0o600)
		}, "/" + ownerName},
		"file": {func(p string) error { return os.WriteFile(p, []byte("mine"), 0o600) }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			binary := installed(t, oldBuild)
			require.NoError(t, tc.make(binary+workingSuffix))
			_, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
			require.ErrorIs(t, err, os.ErrExist)
			assert.FileExists(t, binary+workingSuffix+tc.kept)
			assert.NoDirExists(t, binary+".update")
		})
	}
}

func TestStageClearsAnEmptyWorkingDirectory(t *testing.T) {
	binary := installed(t, oldBuild)
	require.NoError(t, os.Mkdir(binary+workingSuffix, 0o700))
	_, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
	require.NoError(t, err)
	assert.NoDirExists(t, binary+workingSuffix)
}

func TestStageRefusesASecondStageUnderWay(t *testing.T) {
	binary := installed(t, oldBuild)
	unlock, err := lockStaging(binary)
	require.NoError(t, err)
	_, err = stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
	require.ErrorIs(t, err, os.ErrExist)
	assert.NoDirExists(t, binary+workingSuffix)
	unlock()
	_, err = stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
	require.NoError(t, err)
}

func TestStageLeavesAnUnknownStagingDirectory(t *testing.T) {
	binary := installed(t, oldBuild)
	require.NoError(t, os.Mkdir(binary+".update", 0o700))
	_, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, Report{})
	require.ErrorIs(t, err, os.ErrExist)
	assert.DirExists(t, binary+".update")
	assert.Equal(t, oldBuild, read(t, binary))
}

func TestAutoRetriesAfterANetworkFailure(t *testing.T) {
	a, staged, told := auto(t, "pao-v0.34.1", "pao-v0.35.0", "", errors.New("connection reset"))
	_, err := a.Once(t.Context())
	require.Error(t, err)
	_, _ = a.Once(t.Context())
	assert.Len(t, *staged, 2, "a transient failure is tried again")
	assert.Empty(t, *told)
}

func TestAutoIsOffForADevelopmentBuild(t *testing.T) {
	a, staged, _ := auto(t, "devel", "pao-v0.35.0", "", nil)
	a.Ready = func(*Staged) { t.Fatal("a development build staged an update") }
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	a.Run(ctx, 0)
	assert.Empty(t, *staged)
}

func TestAutoRunHandsTheStagedReleaseOn(t *testing.T) {
	a, _, _ := auto(t, "pao-v0.34.1", "pao-v0.35.0", "", nil)
	var got *Staged
	a.Ready = func(s *Staged) { got = s }
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a.Run(ctx, 0)
	require.NotNil(t, got)
	assert.Equal(t, "pao-v0.35.0", got.Tag)
}

func TestConfigCheckRunsTheCandidate(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good")
	bad := filepath.Join(dir, "bad")
	require.NoError(t, os.WriteFile(good, []byte("#!/bin/sh\n[ \"$1 $2 $3\" = \"config check /etc/pao.yaml\" ] || exit 9\n[ -z \"$"+HandoffEnv+"\" ] || exit 8\necho ok\n"), 0o750))
	require.NoError(t, os.WriteFile(bad, []byte("#!/bin/sh\necho 'pao.yaml: unknown field' >&2\nexit 1\n"), 0o750))
	check := ConfigCheck("/etc/pao.yaml", []string{"PATH=" + os.Getenv("PATH"), HandoffEnv + "=3,4"})
	require.NoError(t, check(t.Context(), good))
	err := check(t.Context(), bad)
	require.Error(t, err)
	assert.ErrorContains(t, err, "unknown field")
}

func TestAStagedReleaseCarriesWhereItsOutcomeGoes(t *testing.T) {
	binary := installed(t, oldBuild)
	report := Report{StateDir: t.TempDir(), Pin: tag, From: "pao-v1.2.2"}
	_, err := stageRelease(t.Context(), releaseOf(t, newBuild, newBuild), tag, binary, passCheck, report)
	require.NoError(t, err)
	staged, err := StagedAt(binary)
	require.NoError(t, err)
	require.NotNil(t, staged)
	assert.Equal(t, report, staged.Report)
}

// committing stages build as release tag, under pin, over a node running
// oldBuild, and commits it under a Supervisor, which it returns with the
// binary, the state directory the outcome was recorded in and the commit's
// error.
func committing(t *testing.T, build, pin string) (sup *Supervisor, binary, stateDir string, err error) {
	t.Helper()
	binary = installed(t, oldBuild)
	conf := filepath.Join(filepath.Dir(binary), "pao.yaml")
	require.NoError(t, os.WriteFile(conf, []byte("node: n1\n"), 0o600))
	_, err = stageRelease(t.Context(), releaseOf(t, build, build), tag, binary, passCheck, Report{Pin: pin, From: "pao-v1.2.2"})
	require.NoError(t, err)
	staged, err := StagedAt(binary)
	require.NoError(t, err)
	require.NotNil(t, staged)
	sup = &Supervisor{Args: []string{"run", conf}, Env: os.Environ(), Config: conf, ReadyWithin: 2 * time.Second}
	t.Cleanup(sup.Stop)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	err = staged.Commit(ctx, sup)
	stateDir = t.TempDir()
	require.NoError(t, staged.RecordInstall(stateDir, err))
	return sup, binary, stateDir, err
}

func TestACommittedReleaseThatServesIsRecordedUpdated(t *testing.T) {
	sup, binary, stateDir, err := committing(t, newBuild, "")
	require.NoError(t, err)
	assert.True(t, sup.Running())
	assert.Equal(t, newBuild, read(t, binary))
	assert.NoDirExists(t, binary+".update")
	rec, err := ReadRecord(stateDir)
	require.NoError(t, err)
	require.NotNil(t, rec.Last)
	assert.True(t, rec.Last.Updated)
	assert.Equal(t, "pao-v1.2.2", rec.Last.From, "the staging build's version travels with the release")
	assert.Equal(t, tag, rec.Last.To)
	assert.Empty(t, rec.Failed)
}

func TestACommittedReleaseThatFailsToBootIsRolledBackAndRecorded(t *testing.T) {
	for name, build := range map[string]string{"crash": crashBuild, "never serves": hangBuild} {
		t.Run(name, func(t *testing.T) {
			sup, binary, stateDir, err := committing(t, build, tag)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "rolled back update")
			assert.True(t, sup.Running(), "the previous build serves")
			assert.Equal(t, oldBuild, read(t, binary), "the previous build is back")
			assert.NoDirExists(t, binary+".update")
			rec, err := ReadRecord(stateDir)
			require.NoError(t, err)
			require.NotNil(t, rec.Last)
			assert.False(t, rec.Last.Updated)
			assert.Equal(t, []string{tag}, rec.Failed, "a release that failed to boot is not tried again")
			assert.Equal(t, map[string]string{tag: tag}, rec.FailedPins, "the pin it was staged under is kept")
			o, err := TakeOutcome(stateDir)
			require.NoError(t, err)
			require.NotNil(t, o)
			assert.Contains(t, o.Text(), "did not update itself")
			o, err = TakeOutcome(stateDir)
			require.NoError(t, err)
			assert.Nil(t, o, "reported once")
		})
	}
}

func TestACommitWhereNeitherBuildServesIsLeftForRecover(t *testing.T) {
	binary := installed(t, crashBuild)
	conf := filepath.Join(filepath.Dir(binary), "pao.yaml")
	require.NoError(t, os.WriteFile(conf, []byte("node: n1\n"), 0o600))
	staged, err := stageRelease(t.Context(), releaseOf(t, crashBuild+"#", crashBuild+"#"), tag, binary, passCheck, Report{})
	require.NoError(t, err)
	sup := &Supervisor{Args: []string{"run", conf}, Env: os.Environ(), Config: conf, ReadyWithin: 2 * time.Second}
	require.Error(t, staged.Commit(t.Context(), sup))
	assert.False(t, sup.Running())
	assert.Equal(t, crashBuild, read(t, binary))
	assert.DirExists(t, binary+".update", "a failed rollback is left for inspection")
	recovered, err := Recover(binary)
	require.NoError(t, err)
	assert.Equal(t, tag, recovered)
	assert.Equal(t, crashBuild, read(t, binary))
	assert.NoDirExists(t, binary+".update")
}
