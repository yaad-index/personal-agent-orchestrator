// Package configsync keeps a node's configuration folder in step with a git
// repository the operator maintains (ADR-0135). A sync or a rollback names a
// commit, validates that commit's configuration in a scratch checkout, and
// only then moves the folder to it, so a configuration that does not load is
// never put in place.
package configsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Check validates the configuration whose pao.yaml is at path. It is what
// `pao config check` does.
type Check func(path string) error

// Folder is a configuration folder that is a git working tree.
type Folder struct {
	// Config is the path of the node's pao.yaml, inside the working tree.
	Config string
	// Check validates a candidate configuration.
	Check Check
	// Git is the git binary; empty means "git" on the path.
	Git string
}

// Result says what a sync or rollback did.
type Result struct {
	Previous string // commit the folder was at
	Current  string // commit the folder is at now
	Changed  bool   // the folder moved
	Branch   string // branch checked out; empty when pinned to a commit
	Pushed   bool   // local commits the remote lacked were pushed first
	// Owned is the commit sync made of changes pao made on its own and had
	// not committed; empty when there were none.
	Owned string
	// Rebased says the folder's own commits were replayed on top of new
	// commits of the remote before they were pushed.
	Rebased bool
}

func (f Folder) git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := f.gitRaw(ctx, dir, args...)
	return strings.TrimSpace(out), err
}

// gitRaw is git with stdout returned verbatim, apart from stderr, so
// NUL-delimited output keeps the spaces a path may begin or end with.
func (f Folder) gitRaw(ctx context.Context, dir string, args ...string) (string, error) {
	bin := f.Git
	if bin == "" {
		bin = "git"
	}
	cmd := exec.CommandContext(ctx, bin, append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String() + stdout.String())
		return msg, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, msg)
	}
	return stdout.String(), nil
}

// root is the working tree's top and the config file's path inside it.
func (f Folder) root(ctx context.Context) (top, rel string, err error) {
	dir := filepath.Dir(f.Config)
	top, err = f.git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", fmt.Errorf("%s is not in a git working tree: %w", dir, err)
	}
	abs, err := filepath.Abs(f.Config)
	if err != nil {
		return "", "", err
	}
	if t, e := filepath.EvalSymlinks(top); e == nil {
		top = t
	}
	if a, e := filepath.EvalSymlinks(filepath.Dir(abs)); e == nil {
		abs = filepath.Join(a, filepath.Base(abs))
	}
	rel, err = filepath.Rel(top, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", "", fmt.Errorf("%s is outside its git working tree %s", f.Config, top)
	}
	return top, rel, nil
}

func (f Folder) clean(ctx context.Context, top string) error {
	out, err := f.git(ctx, top, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return err
	}
	if out != "" {
		return errors.New("the configuration folder has uncommitted changes; commit or discard them first:\n" + out)
	}
	return nil
}

// protect refuses a move to commit when it would overwrite a file the working
// tree holds but git does not track (an ignored or untracked setting or
// secret) because the commit tracks that path. Nothing is changed.
func (f Folder) protect(ctx context.Context, top, commit string) error {
	local, err := f.gitRaw(ctx, top, "ls-files", "-z", "--others", "--exclude-standard", "--ignored")
	if err != nil {
		return err
	}
	ign, err := f.gitRaw(ctx, top, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	held := map[string]bool{}
	for _, l := range []string{local, ign} {
		for _, p := range strings.Split(l, "\x00") {
			if p != "" {
				held[p] = true
			}
		}
	}
	if len(held) == 0 {
		return nil
	}
	tracked, err := f.gitRaw(ctx, top, "ls-tree", "-r", "-z", "--name-only", commit)
	if err != nil {
		return err
	}
	files := map[string]bool{}
	var clash []string
	for _, p := range strings.Split(tracked, "\x00") {
		if p == "" {
			continue
		}
		files[p] = true
		for q := p; q != "." && q != "/" && q != ""; q = filepath.Dir(q) {
			if held[q] {
				clash = append(clash, q)
				break
			}
		}
	}
	// A tracked file where the folder holds a directory of local files would
	// replace that directory.
	for h := range held {
		for q := filepath.Dir(h); q != "." && q != "/" && q != ""; q = filepath.Dir(q) {
			if files[q] {
				clash = append(clash, h)
				break
			}
		}
	}
	sort.Strings(clash)
	if len(clash) > 0 {
		return fmt.Errorf("commit %s tracks files the folder holds untracked or ignored; move or remove them first (nothing was changed):\n%s", short(commit), strings.Join(clash, "\n"))
	}
	return nil
}

func (f Folder) submodules(ctx context.Context, dir string) error {
	if _, err := os.Lstat(filepath.Join(dir, ".gitmodules")); os.IsNotExist(err) {
		return nil
	}
	if _, err := f.git(ctx, dir, "submodule", "sync", "--recursive"); err != nil {
		return err
	}
	_, err := f.git(ctx, dir, "submodule", "update", "--init", "--recursive", "--checkout")
	return err
}

// validate checks the configuration at commit in a scratch worktree. Files
// git does not track (an untracked or ignored secret) are not in it.
func (f Folder) validate(ctx context.Context, top, rel, commit string) error {
	tmp, err := os.MkdirTemp("", "pao-config-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // best effort cleanup of a scratch directory
	wt := filepath.Join(tmp, "tree")
	if _, err := f.git(ctx, top, "worktree", "add", "--detach", wt, commit); err != nil {
		return err
	}
	defer f.git(context.WithoutCancel(ctx), top, "worktree", "remove", "--force", wt) //nolint:errcheck // best effort; tmp is removed anyway
	if err := f.submodules(ctx, wt); err != nil {
		return err
	}
	if err := f.Check(filepath.Join(wt, rel)); err != nil {
		return fmt.Errorf("commit %s does not validate: %w", short(commit), err)
	}
	return nil
}

func short(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

func (f Folder) head(ctx context.Context, top string) (commit, branch string, err error) {
	commit, err = f.git(ctx, top, "rev-parse", "HEAD")
	if err != nil {
		return "", "", err
	}
	// The full ref, not --short: a tag of the same name makes --short
	// return "heads/<b>".
	ref, err := f.git(ctx, top, "symbolic-ref", "-q", "HEAD")
	b, onBranch := strings.CutPrefix(ref, "refs/heads/")
	if err != nil || !onBranch {
		b = "" // detached
	}
	return commit, b, nil
}

// Sync fetches the remote (when empty, the one branch follows, else origin,
// as for an agent's write) and moves the folder to the tip of branch (the
// branch checked out when empty), provided that tip validates and the move is a
// fast-forward. A folder pinned by Rollback names its branch to leave the pin.
//
// A commit sync makes of pao's own pending writes stands even when a later
// step fails: the error then names it, and the Result reports it.
func (f Folder) Sync(ctx context.Context, remote, branch string) (res Result, err error) {
	top, rel, err := f.root(ctx)
	if err != nil {
		return Result{}, err
	}
	unlock, err := (Writes{Git: f.Git}).lockDir(ctx, top)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	prev, cur, err := f.head(ctx, top)
	if err != nil {
		return Result{}, err
	}
	if branch == "" {
		branch = cur
	}
	if branch == "" {
		return Result{}, errors.New("the folder is pinned to a commit by a rollback; name the branch to return to with --branch")
	}
	if remote == "" {
		// The remote an agent's write was pushed to, so a retried push goes
		// to the same repository and never to another one.
		if remote = (Writes{Git: f.Git}).remote(ctx, top, branch); remote == "" {
			return Result{}, fmt.Errorf("branch %s has no remote to sync from (or follows a local branch); name one with --remote", branch)
		}
	}
	// The branch on the remote that branch tracks, which may have another
	// name; the same name when it tracks none there.
	up := (Writes{Git: f.Git}).upstream(ctx, top, branch, remote)
	// pao's own writes that were left uncommitted (a commit that failed, or a
	// node stopped before it) are committed now, so they never block a sync;
	// only a change pao did not make is refused.
	var owned string
	if cur != "" {
		// A commit can be made and the record then fail to update: the
		// commit is reported either way.
		var ownErr error
		owned, ownErr = (Writes{Git: f.Git}).commitOwned(ctx, top)
		if owned != "" {
			before := prev
			// Whatever stops the sync from here, the commit is made: it
			// is reported, with the folder where it actually is, so no
			// error reads as if nothing changed.
			defer func() {
				if err == nil {
					return
				}
				res = Result{Previous: before, Current: owned, Branch: cur, Owned: owned}
				if c, b, herr := f.head(context.WithoutCancel(ctx), top); herr == nil {
					res.Current, res.Branch = c, b
				}
				res.Changed = before != res.Current
				err = fmt.Errorf("pao's own uncommitted writes were committed as %s, then the sync stopped (what follows is about the sync after that commit; the folder is at %s): %w", short(owned), short(res.Current), err)
			}()
		}
		if ownErr != nil {
			return Result{}, ownErr
		}
		if owned != "" {
			if prev, _, err = f.head(ctx, top); err != nil {
				return Result{}, err
			}
		}
	}
	// still refuses a checkout that is no longer the one the sync started
	// from, the same commit on the same branch (or the same pin): a switch
	// or detach made in the folder meanwhile (git's own clients do not take
	// pao's lock) is never pushed from nor moved under.
	// at is the commit HEAD should be at, prev until the branch is moved.
	stillAt := func(at, then string) error {
		c, b, err := f.head(ctx, top)
		if err != nil {
			return err
		}
		if c == at && b == cur {
			return nil
		}
		was, is := "branch "+cur, "branch "+b
		if cur == "" {
			was = "a pin"
		}
		if b == "" {
			is = "a pin"
		}
		return fmt.Errorf("the folder's checkout moved from %s at %s to %s at %s while it was synced (a switch or commit made in the folder?); %s", was, short(at), is, short(c), then)
	}
	still := func(then string) error { return stillAt(prev, then) }
	if err := f.clean(ctx, top); err != nil {
		return Result{}, err
	}
	if _, err := f.git(ctx, top, "fetch", "--prune", remote); err != nil {
		return Result{}, err
	}
	// The branch is fetched by name too: the remote's fetch refspec may leave
	// it out (a single-branch clone), and a branch the remote has must never
	// be taken for one it lacks.
	target, found, err := f.fetchUp(ctx, top, remote, up)
	if err != nil {
		return Result{}, err
	}
	hasLocal := cur == branch
	if !hasLocal {
		_, err := f.git(ctx, top, "rev-parse", "--verify", "-q", "refs/heads/"+branch)
		hasLocal = err == nil
	}
	base := "refs/heads/" + branch
	if cur == branch {
		base = "HEAD"
	}
	// old is the local branch's tip this sync works from. Everything is
	// pushed and replayed from it, and the branch is moved only from it, so
	// a commit made in the folder meanwhile (git's own clients do not take
	// pao's lock) is never pushed unvalidated nor dropped.
	var old string
	if hasLocal {
		if old, err = f.git(ctx, top, "rev-parse", "--verify", base+"^{commit}"); err != nil {
			return Result{}, err
		}
	}
	pushed, rebased := false, false
	if !found {
		if !hasLocal {
			return Result{}, fmt.Errorf("no branch %s on %s", up, remote)
		}
		// A local branch the remote does not have yet, such as one whose
		// first push, after an agent's write, failed: it is published once
		// it validates, and the remote's new branch becomes the target.
		if err := f.validate(ctx, top, rel, old); err != nil {
			return Result{}, err
		}
		if err := still("nothing was pushed and the folder was left as it is"); err != nil {
			return Result{}, err
		}
		if _, err := f.git(ctx, top, "push", "-q", remote, old+":refs/heads/"+up); err != nil {
			return Result{}, fmt.Errorf("there is no branch %s on %s, and publishing the folder's branch %s there failed; nothing was changed: %w", up, remote, branch, err)
		}
		if target, err = f.fetchPushed(ctx, top, remote, up); err != nil {
			return Result{}, err
		}
		pushed = true
	}
	// A branch only ahead of the remote holds commits made here, such as an
	// agent's configuration write whose push failed (ADR-0140): they
	// are pushed now, and the remote's tip becomes the local one.
	if hasLocal && !pushed {
		local := old
		if local != target {
			if _, err := f.git(ctx, top, "merge-base", "--is-ancestor", target, local); err == nil {
				// Nothing that does not validate is pushed.
				if err := f.validate(ctx, top, rel, local); err != nil {
					return Result{}, err
				}
				if err := still("nothing was pushed and the folder was left as it is"); err != nil {
					return Result{}, err
				}
				if _, err := f.git(ctx, top, "push", "-q", remote, local+":refs/heads/"+up); err != nil {
					return Result{}, fmt.Errorf("the folder holds commits %s/%s does not have, and pushing them failed; nothing was changed: %w", remote, up, err)
				}
				if target, err = f.fetchPushed(ctx, top, remote, up); err != nil {
					return Result{}, err
				}
				pushed = true
			} else if _, err := f.git(ctx, top, "merge-base", "--is-ancestor", local, target); err != nil {
				// Diverged: the folder's own commits are replayed on top
				// of the remote's, and the result is pushed once it
				// validates. Nothing in the folder changes until then.
				if target, err = f.rebase(ctx, top, rel, remote, up, base, local, target, still); err != nil {
					return Result{}, err
				}
				pushed, rebased = true, true
			}
		}
	}
	if err := f.validate(ctx, top, rel, target); err != nil {
		return Result{}, err
	}
	// The local branch must be able to fast-forward to the validated target
	// before anything changes: a local commit the remote lacks would otherwise
	// stay live, or a switch be left behind by a failed merge.
	if hasLocal && !rebased {
		if _, err := f.git(ctx, top, "merge-base", "--is-ancestor", base, target); err != nil {
			return Result{}, fmt.Errorf("the folder cannot fast-forward to %s/%s (local commits it does not have?); nothing was changed: %w", remote, up, err)
		}
	}
	if err := f.protect(ctx, top, target); err != nil {
		return Result{}, err
	}
	var on string
	if pushed {
		on = fmt.Sprintf("; its commits are on %s/%s already, at %s", remote, up, short(target))
		if rebased {
			on += ", replayed, so reconcile the folder by hand"
		}
	}
	// moved refuses a local branch that is no longer at old.
	moved := func(now string) error {
		return fmt.Errorf("the folder's branch %s moved from %s to %s while it was synced (a commit made in the folder?), so it was left as it is%s", branch, short(old), short(now), on)
	}
	if err := still("so it was left as it is" + on); err != nil {
		return Result{}, err
	}
	if hasLocal {
		if now, err := f.git(ctx, top, "rev-parse", "--verify", base+"^{commit}"); err != nil {
			return Result{}, err
		} else if now != old {
			return Result{}, moved(now)
		}
	}
	// update moves the local branch from old to target only if it is still
	// at old, then brings the checkout along with checkout's rules (a local
	// change is never overwritten); on a refusal the branch is put back.
	update := func(checkout func() error) error {
		if _, err := f.git(ctx, top, "update-ref", "-m", "pao config sync", "refs/heads/"+branch, target, old); err != nil {
			now, _ := f.git(ctx, top, "rev-parse", "--verify", "refs/heads/"+branch)
			return fmt.Errorf("%w: %w", moved(now), err)
		}
		// HEAD is not covered by the ref's expected value: a switch or
		// detach made just before the update is refused here. HEAD on the
		// branch has moved with it.
		at := prev
		if cur == branch {
			at = target
		}
		err := stillAt(at, "so it was left as it is"+on)
		if err == nil {
			err = checkout()
		}
		if err != nil {
			_, _ = f.git(context.WithoutCancel(ctx), top, "update-ref", "-m", "pao config sync: undo", "refs/heads/"+branch, old, target)
			return err
		}
		return nil
	}
	if cur != branch {
		// Leaving a pin or another branch: go straight to the validated
		// target, never through the local branch's older tip, so nothing is
		// checked out that was not validated and protected.
		if hasLocal {
			if err := update(func() error {
				_, err := f.git(ctx, top, "switch", branch)
				return err
			}); err != nil {
				return Result{}, err
			}
		} else {
			// Tracking is set by hand: --track refuses a remote-tracking
			// ref the fetch refspec does not cover.
			if _, err := f.git(ctx, top, "switch", "-c", branch, target); err != nil {
				return Result{}, err
			}
			if _, err := f.git(ctx, top, "config", "branch."+branch+".remote", remote); err != nil {
				return Result{}, err
			}
			if _, err := f.git(ctx, top, "config", "branch."+branch+".merge", "refs/heads/"+up); err != nil {
				return Result{}, err
			}
		}
	}
	if cur == branch && rebased {
		// The branch's old commits are on the remote now, replayed; the
		// folder moves to them. As with reset --keep, a local change is
		// never dropped.
		if err := update(func() error {
			// Stale stat data would read as a local change.
			_, _ = f.git(ctx, top, "update-index", "-q", "--refresh")
			_, err := f.git(ctx, top, "read-tree", "-m", "-u", old, target)
			return err
		}); err != nil {
			return Result{}, fmt.Errorf("the rebased commits are on %s/%s but moving the folder to them failed: %w", remote, up, err)
		}
	} else if _, err := f.git(ctx, top, "merge", "--ff-only", target); err != nil {
		return Result{}, fmt.Errorf("the folder cannot fast-forward to %s/%s: %w", remote, up, err)
	}
	now, _, err := f.head(ctx, top)
	if err != nil {
		return Result{}, err
	}
	if now != target {
		return Result{}, fmt.Errorf("the folder is at %s, not the validated %s", short(now), short(target))
	}
	if err := f.submodules(ctx, top); err != nil {
		return Result{}, fmt.Errorf("configuration moved to %s but updating submodules failed: %w", short(target), err)
	}
	return Result{Previous: prev, Current: now, Changed: prev != now, Branch: branch, Pushed: pushed, Owned: owned, Rebased: rebased}, nil
}

// rebase replays the folder's commits from the point local and target
// diverged onto target, in a scratch worktree, validates the result as
// `pao config check` would, and pushes it to up on remote. It returns the
// remote's new tip. Local commits that include a merge, a conflict, a
// result that does not validate, or a push
// that fails is refused, naming the files for a conflict, with the folder,
// its branches and the remote as they were. A remote tip that no longer
// holds the pushed commits after the push is refused too, with the folder
// as it was.
func (f Folder) rebase(ctx context.Context, top, rel, remote, up, base, local, target string, still func(then string) error) (string, error) {
	// A rebase drops merge commits and with them any change made in the
	// merge itself, so a folder whose own commits include a merge is left
	// for a hand reconcile rather than replayed without it.
	merges, err := f.git(ctx, top, "rev-list", "--merges", target+".."+local)
	if err != nil {
		return "", err
	}
	if merges != "" {
		return "", fmt.Errorf("the folder and %s/%s have both moved, and the folder's own commits include a merge, which replaying would drop; reconcile them by hand (nothing was replayed or pushed). Merge commits:\n%s", remote, up, merges)
	}
	tmp, err := os.MkdirTemp("", "pao-config-rebase-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // best effort cleanup of a scratch directory
	wt := filepath.Join(tmp, "tree")
	if _, err := f.git(ctx, top, "worktree", "add", "--detach", wt, local); err != nil {
		return "", err
	}
	defer f.git(context.WithoutCancel(ctx), top, "worktree", "remove", "--force", wt) //nolint:errcheck // best effort; tmp is removed anyway
	w := Writes{Git: f.Git}
	// rebase.updateRefs=false keeps the rebase to the scratch tree's detached
	// HEAD: with it on, git would move any branch pointing into the replayed
	// commits, such as the folder's own, before the result is validated.
	// --reapply-cherry-picks replays every local commit even when the same
	// patch appears upstream: the remote may have added and then reverted it,
	// and skipping it would drop the change from the folder.
	if _, err := w.run(ctx, wt, w.identity(ctx, wt), "-c", "rebase.updateRefs=false", "rebase", "-q", "--no-autostash", "--reapply-cherry-picks", target); err != nil {
		files, _ := f.git(ctx, wt, "diff", "--name-only", "--diff-filter=U")
		_, _ = f.git(context.WithoutCancel(ctx), wt, "rebase", "--abort")
		if files == "" {
			return "", fmt.Errorf("the folder and %s/%s have both moved, and replaying the folder's commits on the remote's failed; nothing was replayed or pushed: %w", remote, up, err)
		}
		return "", fmt.Errorf("the folder and %s/%s have both moved and their changes conflict; reconcile them by hand (nothing was replayed or pushed). Conflicting files:\n%s", remote, up, files)
	}
	rebased, err := f.git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	if err := f.validate(ctx, top, rel, rebased); err != nil {
		return "", fmt.Errorf("the folder's commits replayed on %s/%s do not validate; nothing was pushed and the folder was not moved: %w", remote, up, err)
	}
	if err := f.protect(ctx, top, rebased); err != nil {
		return "", err
	}
	// A commit made in the folder while the replay ran is not in it: nothing
	// is pushed, and the folder keeps that commit for the next sync.
	if now, err := f.git(ctx, top, "rev-parse", "--verify", base+"^{commit}"); err != nil {
		return "", err
	} else if now != local {
		return "", fmt.Errorf("the folder's branch moved from %s to %s while its commits were replayed (a commit made in the folder?); nothing was pushed and the folder was left as it is", short(local), short(now))
	}
	if err := still("nothing was pushed and the folder was left as it is"); err != nil {
		return "", err
	}
	if _, err := f.git(ctx, top, "push", "-q", remote, rebased+":refs/heads/"+up); err != nil {
		return "", fmt.Errorf("the folder's commits were replayed on %s/%s, but pushing them failed; the folder was not moved: %w", remote, up, err)
	}
	fetched, err := f.fetchPushed(ctx, top, remote, up)
	if err != nil {
		return "", err
	}
	// The remote may have moved again since the push, even backwards by a
	// force-push. The folder moves only to a tip that still holds the replayed
	// commits; otherwise it would drop them.
	if _, err := f.git(ctx, top, "merge-base", "--is-ancestor", rebased, fetched); err != nil {
		return "", fmt.Errorf("the folder's commits were replayed and pushed to %s/%s, but its tip %s no longer holds them (moved since the push?); the folder was not changed, reconcile it by hand: %w", remote, up, short(fetched), err)
	}
	return fetched, nil
}

// fetchUp fetches branch up of remote into refs/remotes/<remote>/<up>, named
// explicitly so it is fetched whatever the remote's fetch refspec covers, and
// returns its commit. found is false only when the remote reports no such
// branch; a remote that cannot be reached is an error.
func (f Folder) fetchUp(ctx context.Context, top, remote, up string) (target string, found bool, err error) {
	src := "refs/heads/" + up
	out, err := f.git(ctx, top, "ls-remote", "--heads", remote, src)
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[1] == src {
			found = true
		}
	}
	if !found {
		return "", false, nil
	}
	dst := "refs/remotes/" + remote + "/" + up
	if _, err := f.git(ctx, top, "fetch", "-q", remote, "+"+src+":"+dst); err != nil {
		return "", true, err
	}
	target, err = f.git(ctx, top, "rev-parse", "--verify", dst+"^{commit}")
	return target, true, err
}

// fetchPushed is the remote's tip of up after a push to it.
func (f Folder) fetchPushed(ctx context.Context, top, remote, up string) (string, error) {
	target, found, err := f.fetchUp(ctx, top, remote, up)
	if err == nil && !found {
		err = fmt.Errorf("branch %s is not on %s after the push", up, remote)
	}
	return target, err
}

// Rollback moves the folder to ref, any commit, tag or branch the repository
// knows, provided it validates. The folder is then pinned to that commit
// (detached) until Sync is told which branch to return to.
func (f Folder) Rollback(ctx context.Context, ref string) (Result, error) {
	if strings.HasPrefix(ref, "-") || ref == "" {
		return Result{}, fmt.Errorf("not a ref: %q", ref)
	}
	top, rel, err := f.root(ctx)
	if err != nil {
		return Result{}, err
	}
	unlock, err := (Writes{Git: f.Git}).lockDir(ctx, top)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	target, err := f.git(ctx, top, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return Result{}, fmt.Errorf("unknown ref %q: %w", ref, err)
	}
	prev, _, err := f.head(ctx, top)
	if err != nil {
		return Result{}, err
	}
	if err := f.clean(ctx, top); err != nil {
		return Result{}, err
	}
	if err := f.validate(ctx, top, rel, target); err != nil {
		return Result{}, err
	}
	if err := f.protect(ctx, top, target); err != nil {
		return Result{}, err
	}
	if _, err := f.git(ctx, top, "checkout", "--detach", target); err != nil {
		return Result{}, err
	}
	if err := f.submodules(ctx, top); err != nil {
		return Result{}, fmt.Errorf("configuration moved to %s but updating submodules failed: %w", short(target), err)
	}
	return Result{Previous: prev, Current: target, Changed: prev != target}, nil
}

// State is where a git-sourced folder stands.
type State struct {
	Commit string // commit checked out
	Branch string // branch checked out; empty when pinned to a commit
}

// State says where the folder stands. An error means it is not a git working
// tree with a commit checked out, so there is nothing to sync.
func (f Folder) State(ctx context.Context) (State, error) {
	top, _, err := f.root(ctx)
	if err != nil {
		return State{}, err
	}
	commit, branch, err := f.head(ctx, top)
	if err != nil {
		return State{}, err
	}
	return State{Commit: commit, Branch: branch}, nil
}
