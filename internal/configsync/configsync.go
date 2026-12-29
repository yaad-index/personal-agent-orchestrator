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
	b, err := f.git(ctx, top, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		b = "" // detached
	}
	return commit, b, nil
}

// Sync fetches the remote (when empty, the one branch follows, else origin,
// as for an agent's write) and moves the folder to the tip of branch (the
// branch checked out when empty), provided that tip validates and the move is a
// fast-forward. A folder pinned by Rollback names its branch to leave the pin.
func (f Folder) Sync(ctx context.Context, remote, branch string) (Result, error) {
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
			return Result{}, fmt.Errorf("branch %s has no remote to sync from; name one with --remote", branch)
		}
	}
	// The branch on the remote that branch tracks, which may have another
	// name; the same name when it tracks none there.
	up := (Writes{Git: f.Git}).upstream(ctx, top, branch, remote)
	if err := f.clean(ctx, top); err != nil {
		return Result{}, err
	}
	if _, err := f.git(ctx, top, "fetch", "--prune", remote); err != nil {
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
	pushed := false
	target, err := f.git(ctx, top, "rev-parse", "--verify", remote+"/"+up+"^{commit}")
	if err != nil {
		if !hasLocal {
			return Result{}, fmt.Errorf("no branch %s on %s: %w", up, remote, err)
		}
		// A local branch the remote does not have yet, such as one whose
		// first push, after an agent's write, failed: it is published once
		// it validates, and the remote's new branch becomes the target.
		local, err := f.git(ctx, top, "rev-parse", "--verify", base+"^{commit}")
		if err != nil {
			return Result{}, err
		}
		if err := f.validate(ctx, top, rel, local); err != nil {
			return Result{}, err
		}
		if _, err := f.git(ctx, top, "push", "-q", remote, "refs/heads/"+branch+":refs/heads/"+up); err != nil {
			return Result{}, fmt.Errorf("there is no branch %s on %s, and publishing the folder's branch %s there failed; nothing was changed: %w", up, remote, branch, err)
		}
		if _, err := f.git(ctx, top, "fetch", remote); err != nil {
			return Result{}, err
		}
		if target, err = f.git(ctx, top, "rev-parse", "--verify", remote+"/"+up+"^{commit}"); err != nil {
			return Result{}, err
		}
		pushed = true
	}
	// A branch only ahead of the remote holds commits made here, such as an
	// agent's configuration write whose push failed (ADR-0140): they
	// are pushed now, and the remote's tip becomes the local one.
	if hasLocal && !pushed {
		local, err := f.git(ctx, top, "rev-parse", "--verify", base+"^{commit}")
		if err != nil {
			return Result{}, err
		}
		if local != target {
			if _, err := f.git(ctx, top, "merge-base", "--is-ancestor", target, local); err == nil {
				// Nothing that does not validate is pushed.
				if err := f.validate(ctx, top, rel, local); err != nil {
					return Result{}, err
				}
				if _, err := f.git(ctx, top, "push", "-q", remote, "refs/heads/"+branch+":refs/heads/"+up); err != nil {
					return Result{}, fmt.Errorf("the folder holds commits %s/%s does not have, and pushing them failed; nothing was changed: %w", remote, up, err)
				}
				if _, err := f.git(ctx, top, "fetch", remote); err != nil {
					return Result{}, err
				}
				if target, err = f.git(ctx, top, "rev-parse", "--verify", remote+"/"+up+"^{commit}"); err != nil {
					return Result{}, err
				}
				pushed = true
			}
		}
	}
	if err := f.validate(ctx, top, rel, target); err != nil {
		return Result{}, err
	}
	// The local branch must be able to fast-forward to the validated target
	// before anything changes: a local commit the remote lacks would otherwise
	// stay live, or a switch be left behind by a failed merge.
	if hasLocal {
		if _, err := f.git(ctx, top, "merge-base", "--is-ancestor", base, target); err != nil {
			return Result{}, fmt.Errorf("the folder cannot fast-forward to %s/%s (local commits it does not have?); nothing was changed: %w", remote, up, err)
		}
	}
	if err := f.protect(ctx, top, target); err != nil {
		return Result{}, err
	}
	if cur != branch {
		// Leaving a pin or another branch: go straight to the validated
		// target, never through the local branch's older tip, so nothing is
		// checked out that was not validated and protected.
		if hasLocal {
			if _, err := f.git(ctx, top, "switch", "-C", branch, target); err != nil {
				return Result{}, err
			}
		} else {
			if _, err := f.git(ctx, top, "switch", "-c", branch, "--track", remote+"/"+up); err != nil {
				return Result{}, err
			}
		}
	}
	if _, err := f.git(ctx, top, "merge", "--ff-only", target); err != nil {
		return Result{}, fmt.Errorf("the folder cannot fast-forward to %s/%s: %w", remote, up, err)
	}
	now, _, err := f.head(ctx, top)
	if err != nil {
		return Result{}, err
	}
	if now != target {
		return Result{}, fmt.Errorf("the folder is at %s, not the validated %s", short(now), short(target))
	}
	return Result{Previous: prev, Current: now, Changed: prev != now, Branch: branch, Pushed: pushed}, nil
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
	return Result{Previous: prev, Current: target, Changed: prev != target}, nil
}
