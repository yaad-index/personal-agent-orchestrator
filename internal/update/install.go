package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// Lifecycle runs in a supervisor that survives a failed start. Migrate must
// either leave configuration unchanged or return an undo function, including
// on partial failure. Restart must wait for readiness and stop a failed build
// before returning an error. It is called again after restoring the old build.
type Lifecycle interface {
	Migrate(ctx context.Context, binary string) (undo func() error, err error)
	Restart(ctx context.Context, binary string) error
}

// Vet vets a downloaded build at candidate before it replaces the running
// one, typically by running its own `pao config check` against the node's
// configuration. An error keeps the running build in place.
type Vet func(ctx context.Context, candidate string) error

// ErrConfigCheck marks a candidate build its Vet refused.
var ErrConfigCheck = errors.New("the new build refused the configuration")

// Staging layout: one transaction per binary, staged in <binary>.update on the
// same filesystem so the swap is an atomic rename.
const (
	stagedName   = "new"
	previousName = "previous"
	stateName    = "state.json"
)

// stage records, beside the staged build, which release it is and how far its
// install went, so another process (a supervisor) or a later start can carry
// the install on or undo it.
type stage struct {
	Tag string `json:"tag"`
	// Swapped is set before the staged build is renamed over the binary: from
	// then until the install finishes, the previous build in the staging
	// directory is the one to put back.
	Swapped bool `json:"swapped,omitempty"`
	// StateDir and Pin are where the install's outcome is recorded and the
	// pin the release was staged under (Report).
	StateDir string `json:"state_dir,omitempty"`
	Pin      string `json:"pin,omitempty"`
	// From is the version of the build that staged the release.
	From string `json:"from,omitempty"`
}

// Report says where a staged release's install records its outcome: the state
// directory of the build that staged it, and the pin in effect then. It
// travels with the staged release, so a supervisor that started the node under
// an earlier configuration records the outcome where the build it starts
// reads it, under the pin the release was tried with.
type Report struct {
	StateDir string
	Pin      string
	// From is the version of the build that staged the release, the one an
	// update moves from.
	From string
}

// Staged is a release downloaded, checksum-verified and vetted beside the
// binary it is to replace, not yet swapped in.
type Staged struct {
	Tag    string
	Binary string
	// Report is where its install records the outcome; an empty StateDir
	// leaves that to the installer.
	Report Report
}

func (s *Staged) dir() string { return s.Binary + ".update" }

// Install replaces a regular executable at an absolute path after approval.
// The release tag must be the one approved. A failed recovery leaves the
// staging directory in place for inspection and blocks subsequent installs.
func Install(ctx context.Context, tag, binary string, node Lifecycle) error {
	return install(ctx, releaseClient(), tag, binary, node)
}

func install(ctx context.Context, client *http.Client, tag, binary string, node Lifecycle) error {
	if node == nil {
		return errors.New("update requires an absolute path and a supervisor")
	}
	s, err := stageRelease(ctx, client, tag, binary, nil, Report{})
	if err != nil {
		return err
	}
	return s.Commit(ctx, node)
}

// Stage downloads release tag beside binary, verifies it against the
// release's SHA256SUMS, and runs check on it, all while the running build
// keeps serving. Nothing replaces binary yet: Commit does. On any failure the
// staging directory is removed and binary is untouched. report is kept with
// the staged release for whoever installs it.
func Stage(ctx context.Context, tag, binary string, check Vet, report Report) (*Staged, error) {
	return stageRelease(ctx, releaseClient(), tag, binary, check, report)
}

func stageRelease(ctx context.Context, client *http.Client, tag, binary string, check Vet, report Report) (_ *Staged, err error) {
	if !filepath.IsAbs(binary) {
		return nil, errors.New("update requires an absolute path and a supervisor")
	}
	info, err := os.Lstat(binary)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return nil, errors.New("expected a regular executable")
	}
	s := &Staged{Tag: tag, Binary: binary, Report: report}
	if _, err = os.Lstat(s.dir()); err == nil {
		return nil, fmt.Errorf("an unfinished update is in %s: %w", s.dir(), os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// The release is built in a working directory of its own and published
	// as <binary>.update only once it is verified, vetted and its stage
	// written, so a stop part-way leaves no staging directory Recover cannot
	// read. The lock keeps a second stage out, so a working directory found
	// under it was left by a stopped one: it is cleared if it carries this
	// updater's mark, and anything else there is left alone.
	unlock, err := lockStaging(binary)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err = clearWorking(binary); err != nil {
		return nil, err
	}
	work, err := makeWorking(binary)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(work))
		}
	}()
	candidate := filepath.Join(work, stagedName)
	if err = download(ctx, client, tag, candidate, info.Mode().Perm()); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if check != nil {
		if err = check(ctx, candidate); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrConfigCheck, err)
		}
	}
	if err = writeStage(work, stage{Tag: tag, StateDir: report.StateDir, Pin: report.Pin, From: report.From}); err != nil {
		return nil, err
	}
	// Renaming onto an existing empty directory would replace it, so make
	// sure there is none: <binary>.update is never taken over.
	if _, err = os.Lstat(s.dir()); err == nil {
		return nil, fmt.Errorf("an unfinished update is in %s: %w", s.dir(), os.ErrExist)
	}
	if err = os.Rename(work, s.dir()); err != nil {
		return nil, err
	}
	return s, nil
}

// Beside binary, staging also uses <binary>.update.lock, held while a release
// is staged, and <binary>.update-working, the one directory a release is built
// in. The working directory carries ownerName with ownerMark from its start.
const (
	lockSuffix    = ".update.lock"
	workingSuffix = ".update-working"
	ownerName     = "owner"
	ownerMark     = "pao self-update staging\n"
)

// lockStaging takes the staging lock beside binary without waiting: a stage
// already under way, in this process or another, refuses this one.
func lockStaging(binary string) (unlock func(), err error) {
	f, err := os.OpenFile(binary+lockSuffix, os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the staging lock: %w", err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("another update is staging beside %s: %w", binary, os.ErrExist)
		}
		return nil, fmt.Errorf("take the staging lock: %w", err)
	}
	return func() { _ = f.Close() }, nil
}

// clearWorking removes the working directory a stopped stage left beside
// binary. It must be called with the staging lock held. Only a directory this
// updater made is removed: an empty one (a stop right after it was made) or
// one carrying its mark. Anything else at that path is left for inspection
// and refuses the stage.
func clearWorking(binary string) error {
	dir := binary + workingSuffix
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	unknown := fmt.Errorf("%s is not a staging directory this updater made; move it away: %w", dir, os.ErrExist)
	if !info.IsDir() {
		return unknown
	}
	if os.Remove(dir) == nil {
		return nil
	}
	if !marked(dir) {
		return unknown
	}
	return os.RemoveAll(dir)
}

// marked reports whether dir carries this updater's mark: a regular file
// ownerName holding exactly ownerMark.
func marked(dir string) bool {
	owner := filepath.Join(dir, ownerName)
	if oi, err := os.Lstat(owner); err != nil || !oi.Mode().IsRegular() {
		return false
	}
	b, err := os.ReadFile(owner)
	return err == nil && string(b) == ownerMark
}

// makeWorking makes the working directory beside binary, with this updater's
// mark. It must be called with the staging lock held.
func makeWorking(binary string) (string, error) {
	dir := binary + workingSuffix
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, ownerName), []byte(ownerMark), 0o600); err != nil {
		return "", errors.Join(err, os.RemoveAll(dir))
	}
	return dir, nil
}

// StagedAt returns the release staged beside binary and not yet swapped in, nil
// when there is none.
func StagedAt(binary string) (*Staged, error) {
	st, ok, err := readStage(binary + ".update")
	if err != nil || !ok {
		return nil, err
	}
	if st.Swapped {
		return nil, fmt.Errorf("an install into %s was interrupted; inspect %s.update", binary, binary)
	}
	return &Staged{Tag: st.Tag, Binary: binary, Report: Report{StateDir: st.StateDir, Pin: st.Pin, From: st.From}}, nil
}

// Discard removes a staged release that will not be installed.
func (s *Staged) Discard() error { return os.RemoveAll(s.dir()) }

// Commit swaps the staged build in under node: it keeps the previous build,
// renames the staged one over the binary, migrates and starts it. If either
// fails, the previous build and the configuration are put back and the
// previous build started again.
func (s *Staged) Commit(ctx context.Context, node Lifecycle) (err error) {
	if node == nil {
		return errors.New("update requires an absolute path and a supervisor")
	}
	dir := s.dir()
	keep := false
	defer func() {
		if !keep {
			err = errors.Join(err, os.RemoveAll(dir))
		}
	}()
	candidate, backup := filepath.Join(dir, stagedName), filepath.Join(dir, previousName)
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.Link(s.Binary, backup); err != nil {
		return fmt.Errorf("back up binary: %w", err)
	}
	if err = writeStage(dir, stage{Tag: s.Tag, Swapped: true, StateDir: s.Report.StateDir, Pin: s.Report.Pin, From: s.Report.From}); err != nil {
		return err
	}
	if err = os.Rename(candidate, s.Binary); err != nil {
		return fmt.Errorf("install binary: %w", err)
	}
	undo, err := node.Migrate(ctx, s.Binary)
	if err != nil {
		err = fmt.Errorf("migrate configuration: %w", err)
	} else if err = ctx.Err(); err == nil {
		if err = node.Restart(ctx, s.Binary); err == nil {
			return nil
		}
		err = fmt.Errorf("start updated build: %w", err)
	}
	// Cancellation of the attempted update must not cancel recovery.
	restore := os.Rename(backup, s.Binary)
	if undo != nil {
		restore = errors.Join(restore, undo())
	}
	if restore == nil {
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		restore = node.Restart(recovery, s.Binary)
	}
	if restore != nil {
		keep = true
		return errors.Join(err, fmt.Errorf("rollback failed (inspect %s): %w", dir, restore))
	}
	return fmt.Errorf("rolled back update: %w", err)
}

// Recover finishes an install a stopped process left beside binary, for a
// start that is not a supervisor's: a build swapped in whose install never
// finished (the supervisor was killed before the new build served) is
// replaced by the previous one, and a staged release never swapped in is
// dropped. It returns the release that was rolled back, empty when none was.
// A staging directory it does not recognise is left for inspection, which
// blocks further installs.
func Recover(binary string) (rolledBack string, err error) {
	dir := binary + ".update"
	st, ok, err := readStage(dir)
	if err != nil || !ok {
		return "", err
	}
	if st.Swapped {
		backup := filepath.Join(dir, previousName)
		if _, err := os.Stat(backup); err == nil {
			if err := os.Rename(backup, binary); err != nil {
				return "", fmt.Errorf("put back the previous build (inspect %s): %w", dir, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		rolledBack = st.Tag
	}
	return rolledBack, os.RemoveAll(dir)
}

func writeStage(dir string, st stage) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, stateName+".tmp")
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, stateName))
}

// readStage reads dir's stage; ok is false when dir does not exist. Anything
// else that is not a staging directory this updater made is an error, and
// nothing in it is touched: it must be a directory (not a link) carrying this
// updater's mark, with a stage that names a pao release tag. Only then may a
// caller rename or remove anything in it.
func readStage(dir string) (st stage, ok bool, err error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return st, false, nil
	}
	if err != nil {
		return st, false, err
	}
	if !info.IsDir() || !marked(dir) {
		return st, false, fmt.Errorf("%s is not a staging directory this updater made; inspect it and move it away", dir)
	}
	b, err := os.ReadFile(filepath.Join(dir, stateName))
	if err != nil {
		return st, false, fmt.Errorf("an unfinished update is in %s: %w", dir, err)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, false, fmt.Errorf("an unfinished update in %s is damaged: %w", dir, err)
	}
	if !releaseTag.MatchString(st.Tag) {
		return st, false, fmt.Errorf("an unfinished update in %s names %q, not a pao release tag; inspect it", dir, st.Tag)
	}
	return st, true, nil
}
