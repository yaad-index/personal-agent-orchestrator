package configsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// Writes commits an agent's configuration write on a git-sourced folder and
// pushes it, so the working tree is left clean and `pao config sync` keeps
// working (ADR-0140). It uses the working tree's own
// setup: its checked-out branch, that branch's remote, and git's identity and
// credentials as configured there.
type Writes struct {
	// Git is the git binary; empty means "git" on the path.
	Git string
}

// Committed is what a commit did in one git working tree.
type Committed struct {
	// Top is the working tree's top directory.
	Top string
	// Commit is the commit made.
	Commit string
	// Branch is the branch it was made on.
	Branch string
	// Remote is the remote it was pushed to; empty when the branch has none.
	Remote string
	// Upstream is the branch on Remote it was pushed to: the one Branch
	// tracks there, which may have another name, else Branch itself.
	Upstream string
	// Pushed says the push succeeded.
	Pushed bool
	// PushErr is why it was not pushed, nil when it was or when there is no
	// remote to push to. The commit stays, and the next sync pushes it.
	PushErr error
}

// ErrPinned marks a commit refused because the working tree is pinned to a
// commit by a rollback. A sync leaving the pin refuses the uncommitted change
// too, so it is committed or reverted by hand.
var ErrPinned = errors.New("the working tree is pinned to a commit by a rollback")

// Fallback identity, used only when the working tree has none configured, so
// a commit never fails after its write for want of a name.
const (
	fallbackName  = "pao"
	fallbackEmail = "pao@localhost"
)

func (w Writes) run(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	out, err := w.runRaw(ctx, dir, env, args...)
	return strings.TrimSpace(out), err
}

// runRaw is run with stdout returned verbatim, so output whose leading
// spaces mean something, as in "git status --porcelain", keeps them.
func (w Writes) runRaw(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	return w.runInput(ctx, dir, env, nil, args...)
}

// runInput is runRaw with stdin fed from input when it is not nil.
func (w Writes) runInput(ctx context.Context, dir string, env []string, input []byte, args ...string) (string, error) {
	bin := w.Git
	if bin == "" {
		bin = "git"
	}
	cmd := exec.CommandContext(ctx, bin, append([]string{"-C", dir}, args...)...)
	// LC_ALL=C keeps git's messages in English, so a rejected push is told
	// apart from other failures whatever the node's locale.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	// GIT_LITERAL_PATHSPECS=1 makes every path after "--" name that one file:
	// a written file named like a glob (profiles[1]/a.yaml) must never match
	// another (profiles1/a.yaml), or Ready and the commit would decide on, and
	// commit, the wrong file. check-ignore takes plain path names, not
	// pathspecs, and refuses the setting, so it runs without it.
	if len(args) == 0 || args[0] != "check-ignore" {
		cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=1")
	}
	cmd.Env = append(cmd.Env, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String() + stdout.String())
		return msg, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, msg)
	}
	return stdout.String(), nil
}

// tree is the files of one change that lie in one git working tree, relative
// to its top.
type tree struct {
	top  string
	rels []string
}

// trees groups files by the git working tree each lies in. A file in no
// working tree (no .git above it, as git looks) is left out. A file under a
// .git that git cannot read (no git binary, or git refusing the folder as
// owned by another user) is an error, never left out: leaving it out would
// skip the checks and the commit a git-sourced folder needs. A file need not
// exist yet: its nearest existing directory is what is asked.
func (w Writes) trees(ctx context.Context, files []string) ([]tree, error) {
	byTop := map[string]*tree{}
	var order []string
	for _, f := range files {
		abs, err := filepath.Abs(f)
		if err != nil {
			return nil, err
		}
		dir, rest := filepath.Dir(abs), filepath.Base(abs)
		for {
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				break
			}
			up := filepath.Dir(dir)
			if up == dir {
				break
			}
			rest = filepath.Join(filepath.Base(dir), rest)
			dir = up
		}
		top, err := w.run(ctx, dir, nil, "rev-parse", "--show-toplevel")
		if err != nil {
			if !config.InGitTree(dir) {
				continue // not in a working tree
			}
			return nil, fmt.Errorf("%s is in a git working tree that git cannot read: %w", f, err)
		}
		if t, e := filepath.EvalSymlinks(top); e == nil {
			top = t
		}
		if d, e := filepath.EvalSymlinks(dir); e == nil {
			dir = d
		}
		rel, err := filepath.Rel(top, filepath.Join(dir, rest))
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil, fmt.Errorf("%s is outside its git working tree %s", f, top)
		}
		t, ok := byTop[top]
		if !ok {
			t = &tree{top: top}
			byTop[top] = t
			order = append(order, top)
		}
		t.rels = append(t.rels, filepath.ToSlash(rel))
	}
	out := make([]tree, 0, len(order))
	for _, top := range order {
		out = append(out, *byTop[top])
	}
	return out, nil
}

// Ready is asked before files are written. It refuses a change that could
// not be committed for an agent: a working tree pinned to a commit by a
// rollback, where a commit would be left behind by the next sync, and files
// with uncommitted changes already, which the agent's commit would take in
// with its own. It returns the files to commit once written: those in a
// working tree, less those git ignores and those that are there already but
// untracked, which the operator keeps out of the repository and an agent's
// commit must not put in it. The working trees guard lies in are held to the
// same pin check, and to the same refusal when git cannot read them, though
// nothing in them is written or committed: the configuration folder is
// checked so even when a change writes only outside it. Nothing is changed.
func (w Writes) Ready(ctx context.Context, files, guard []string) ([]string, error) {
	trees, err := w.trees(ctx, files)
	if err != nil {
		return nil, err
	}
	guarded, err := w.trees(ctx, guard)
	if err != nil {
		return nil, err
	}
	for _, g := range guarded {
		if !slices.ContainsFunc(trees, func(t tree) bool { return t.top == g.top }) {
			trees = append(trees, tree{top: g.top})
		}
	}
	var commit []string
	for _, t := range trees {
		if ref, err := w.run(ctx, t.top, nil, "symbolic-ref", "-q", "HEAD"); err != nil || !strings.HasPrefix(ref, "refs/heads/") {
			return nil, fmt.Errorf("%s is pinned to a commit by a rollback; return it to a branch with 'pao config sync --branch <name>' first", t.top)
		}
		if len(t.rels) == 0 {
			continue // guarded only; nothing written there
		}
		out, err := w.run(ctx, t.top, nil, append([]string{"status", "--porcelain", "--untracked-files=no", "--"}, t.rels...)...)
		if err != nil {
			return nil, err
		}
		if out != "" {
			return nil, fmt.Errorf("files the change writes have uncommitted changes in %s; commit or discard them first:\n%s", t.top, out)
		}
		for _, r := range t.rels {
			if _, err := w.run(ctx, t.top, nil, "check-ignore", "-q", "--", r); err == nil {
				continue // ignored
			}
			path := filepath.Join(t.top, filepath.FromSlash(r))
			if _, err := os.Lstat(path); err == nil {
				if _, err := w.run(ctx, t.top, nil, "ls-files", "--error-unmatch", "--", r); err != nil {
					continue // there already, untracked
				}
			}
			commit = append(commit, path)
		}
	}
	return commit, nil
}

// Commit commits files, already written and as Ready returned them, in each
// git working tree they lie in, as one commit per tree with message, and pushes each to its branch's
// remote. A file git ignores (a secret kept out of the repository) is left
// out and stays uncommitted, as it was. A tree with nothing to commit is
// skipped. An error is a commit that failed, which leaves that tree's files
// written but uncommitted; a failed push is not an error but PushErr on its
// commit, which stays and the next sync pushes.
func (w Writes) Commit(ctx context.Context, files []string, message string) ([]Committed, error) {
	trees, err := w.trees(ctx, files)
	if err != nil {
		return nil, err
	}
	var done []Committed
	for _, t := range trees {
		c, ok, err := w.commitTree(ctx, t, message, true)
		if err != nil {
			return done, fmt.Errorf("%s: %w", t.top, err)
		}
		if ok {
			done = append(done, c)
		}
	}
	return done, nil
}

// commitTree commits t's files with message and, when push is set, pushes the
// commit to the branch's remote.
func (w Writes) commitTree(ctx context.Context, t tree, message string, push bool) (Committed, bool, error) {
	var rels []string
	for _, r := range t.rels {
		// check-ignore exits 0 for an ignored path and 1 for one that is
		// not; a tracked file is never reported as ignored.
		if _, err := w.run(ctx, t.top, nil, "check-ignore", "-q", "--", r); err == nil {
			continue
		}
		// A path neither on disk nor tracked (removing a file that was
		// never there) has nothing to commit.
		if _, err := os.Lstat(filepath.Join(t.top, filepath.FromSlash(r))); err != nil {
			if _, err := w.run(ctx, t.top, nil, "ls-files", "--error-unmatch", "--", r); err != nil {
				continue
			}
		}
		rels = append(rels, r)
	}
	if len(rels) == 0 {
		return Committed{}, false, nil
	}
	ref, err := w.run(ctx, t.top, nil, "symbolic-ref", "-q", "HEAD")
	branch, onBranch := strings.CutPrefix(ref, "refs/heads/")
	if err != nil || !onBranch {
		return Committed{}, false, fmt.Errorf("%w, so the change was not committed", ErrPinned)
	}
	if _, err := w.run(ctx, t.top, nil, append([]string{"add", "-A", "--"}, rels...)...); err != nil {
		return Committed{}, false, err
	}
	if _, err := w.run(ctx, t.top, nil, append([]string{"diff", "--cached", "--quiet", "--"}, rels...)...); err == nil {
		return Committed{}, false, nil // nothing to commit
	}
	if _, err := w.run(ctx, t.top, w.identity(ctx, t.top), append([]string{"commit", "-q", "-m", message, "--"}, rels...)...); err != nil {
		return Committed{}, false, err
	}
	head, err := w.run(ctx, t.top, nil, "rev-parse", "HEAD")
	if err != nil {
		return Committed{}, false, err
	}
	return w.publish(ctx, t.top, branch, head, push), true, nil
}

// publish is the commit head just made on branch in the working tree at top,
// pushed to the branch's remote when push is set.
func (w Writes) publish(ctx context.Context, top, branch, head string, push bool) Committed {
	c := Committed{Top: top, Commit: head, Branch: branch}
	c.Remote = w.remote(ctx, top, branch)
	if c.Remote != "" && push {
		c.Upstream = w.upstream(ctx, top, branch, c.Remote)
		_, c.PushErr = w.run(ctx, top, nil, "push", "-q", c.Remote, "refs/heads/"+branch+":refs/heads/"+c.Upstream)
		c.Pushed = c.PushErr == nil
	}
	return c
}

// identity is the fallback author and committer, only for a working tree
// with no identity of its own configured.
func (w Writes) identity(ctx context.Context, top string) []string {
	var env []string
	if v, err := w.run(ctx, top, nil, "config", "user.name"); err != nil || v == "" {
		env = append(env, "GIT_AUTHOR_NAME="+fallbackName, "GIT_COMMITTER_NAME="+fallbackName)
	}
	if v, err := w.run(ctx, top, nil, "config", "user.email"); err != nil || v == "" {
		env = append(env, "GIT_AUTHOR_EMAIL="+fallbackEmail, "GIT_COMMITTER_EMAIL="+fallbackEmail)
	}
	return env
}

// remote is the remote branch follows: its configured remote, else origin
// when it has none configured. It is empty when the tree has neither, and
// when branch follows something that is not a named remote, such as "." for
// a local upstream branch: a change is never sent to origin in its place.
func (w Writes) remote(ctx context.Context, top, branch string) string {
	names, err := w.run(ctx, top, nil, "remote")
	if err != nil {
		return ""
	}
	have := strings.Fields(names)
	if r, err := w.run(ctx, top, nil, "config", "branch."+branch+".remote"); err == nil && r != "" {
		if slices.Contains(have, r) {
			return r
		}
		return ""
	}
	if slices.Contains(have, "origin") {
		return "origin"
	}
	return ""
}

// upstream is the branch on remote that branch tracks: the one its
// branch.<name>.merge names when it tracks remote, else the same name.
func (w Writes) upstream(ctx context.Context, top, branch, remote string) string {
	if r, err := w.run(ctx, top, nil, "config", "branch."+branch+".remote"); err != nil || r != remote {
		return branch
	}
	m, err := w.run(ctx, top, nil, "config", "branch."+branch+".merge")
	if err != nil || !strings.HasPrefix(m, "refs/heads/") {
		return branch
	}
	return strings.TrimPrefix(m, "refs/heads/")
}
