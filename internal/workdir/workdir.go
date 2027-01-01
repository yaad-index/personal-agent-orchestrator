// Package workdir provisions the isolated working directory of an agent
// (ADR-0006 point 2). Each agent gets a directory of its own under one
// root, made from a source: a git clone or a set of pushed files. The
// directory is created fresh, never reused, and is removed only by an explicit
// call after the agent's outputs are harvested. Isolation here is separate
// working state, not a sandbox: the agent still runs as the node's user.
package workdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Limits on pushed files. They bound what one spawn request can write; a
// profile that needs more clones a repository instead.
const (
	MaxFiles = 1000
	MaxBytes = 16 << 20
)

// DefaultCloneTimeout bounds a git clone.
const DefaultCloneTimeout = 5 * time.Minute

var (
	// ErrExists is returned when the agent's directory already exists.
	ErrExists = errors.New("workdir already exists")
	// ErrBadSource is returned for a source that is malformed or unsafe.
	ErrBadSource = errors.New("bad workdir source")
)

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Git is a git clone source.
type Git struct {
	// URL is the repository to clone.
	URL string
	// Ref is a branch or tag to check out. Empty means the default branch.
	Ref string
	// Checkout is a ref to fetch and check out, detached, in place of Ref:
	// any ref the remote serves, such as a pull request's head
	// (pull/<n>/head), or a commit. It is a launch's, not the profile's, and
	// needs a Dir.
	Checkout string
	// Dir is the directory inside the workdir the repository goes in; empty
	// is the workdir itself. With one, the workdir's own files, pao's
	// instructions file among them, are apart from the repository's.
	Dir string
}

// checkDir reports whether dir may hold a clone: a clean relative path,
// below the workdir, none of whose parts is hidden, so it never lands in
// .git or in a directory pao or a backend keeps.
func checkDir(dir string) error {
	if dir == "" {
		return nil
	}
	if !filepath.IsLocal(dir) || filepath.Clean(dir) != dir || strings.Contains(dir, `\`) {
		return fmt.Errorf("%w: git dir %q must be a clean path inside the working directory", ErrBadSource, dir)
	}
	for _, part := range strings.Split(filepath.ToSlash(dir), "/") {
		if strings.HasPrefix(part, ".") {
			return fmt.Errorf("%w: git dir %q must not be or be inside a hidden directory", ErrBadSource, dir)
		}
	}
	return nil
}

// checkoutPattern is what a checkout may be: a refname's characters, so it
// can't be read as an option or as a refspec that writes a local ref.
var checkoutPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]*$`)

// CheckRef reports whether ref may be fetched as a checkout: a branch, a
// tag, a ref such as pull/<n>/head, or a commit, and nothing git could take
// as an option, a refspec, a range or a pattern.
func CheckRef(ref string) error {
	switch {
	case ref == "":
		return fmt.Errorf("%w: the ref to check out is empty", ErrBadSource)
	case len(ref) > 255:
		return fmt.Errorf("%w: the ref to check out is longer than 255 characters", ErrBadSource)
	case !checkoutPattern.MatchString(ref),
		strings.Contains(ref, ".."), strings.Contains(ref, "//"), strings.Contains(ref, "/."),
		strings.HasSuffix(ref, "/"), strings.HasSuffix(ref, "."), strings.HasSuffix(ref, ".lock"):
		return fmt.Errorf("%w: %q is not a ref to check out: a branch, a tag, a ref such as pull/<n>/head, or a commit", ErrBadSource, ref)
	}
	return nil
}

// Source says what a workdir is made from. Exactly one of Git and Files is set.
type Source struct {
	Git *Git
	// Files are pushed files: slash-separated relative path to content.
	Files map[string][]byte
}

// Provisioner makes and removes workdirs under Root.
type Provisioner struct {
	// Root holds one directory per agent. It is created if missing.
	Root string
	// TempRoot holds one temp folder per agent, beside the workdirs (#1153):
	// what the agent's harness and tools write to its temp folder lands
	// there, never harvested, and goes when the agent does. Empty keeps none.
	TempRoot string
	// AllowLocal permits cloning from the local file system (file:// URLs and
	// plain paths). Off by default: a profile from another author must not be
	// able to copy a repository off this machine into an agent's reach.
	AllowLocal bool
	// CloneTimeout bounds a clone; DefaultCloneTimeout if zero.
	CloneTimeout time.Duration
}

// Dir returns the directory the named agent's workdir lives in. It does not
// check that the name is valid; Provision and Remove do.
func (p *Provisioner) Dir(name string) string { return filepath.Join(p.Root, name) }

// Provision creates the named agent's workdir from src and returns its path.
// The directory must not already exist, so an agent never inherits another's
// files. On failure nothing is left behind.
func (p *Provisioner) Provision(ctx context.Context, name string, src Source) (string, error) {
	if !namePattern.MatchString(name) {
		return "", fmt.Errorf("%w: agent name %q", ErrBadSource, name)
	}
	if err := Validate(src); err != nil {
		return "", err
	}
	if err := os.MkdirAll(p.Root, 0o700); err != nil {
		return "", err
	}
	dir := p.Dir(name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("%w: %s", ErrExists, name)
		}
		return "", err
	}

	var err error
	if src.Git != nil {
		err = p.clone(ctx, dir, *src.Git)
	} else {
		err = writeFiles(dir, src.Files)
	}
	if err != nil {
		// The directory was created above by this call and is ours to remove.
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// Seed creates the named agent's workdir empty, has fill fill it, and returns
// its path: a workdir made from something other than a source, such as a
// harvest (ADR-0089). As for Provision, the directory must not already exist,
// and on failure nothing is left behind.
func (p *Provisioner) Seed(name string, fill func(dir string) error) (string, error) {
	if !namePattern.MatchString(name) {
		return "", fmt.Errorf("%w: agent name %q", ErrBadSource, name)
	}
	if err := os.MkdirAll(p.Root, 0o700); err != nil {
		return "", err
	}
	dir := p.Dir(name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("%w: %s", ErrExists, name)
		}
		return "", err
	}
	if err := fill(dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// Remove deletes the named agent's workdir. Removing one that does not exist
// is not an error. Callers harvest first (ADR-0006 point 4).
func (p *Provisioner) Remove(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("%w: agent name %q", ErrBadSource, name)
	}
	return os.RemoveAll(p.Dir(name))
}

// Validate reports whether src could be provisioned, without touching the file
// system: the source is exactly one kind, a git location cannot be read as an
// option, and pushed files are clean relative paths within the limits. A
// profile uses it to refuse a bad source when it is loaded, not when it spawns.
func Validate(src Source) error {
	switch {
	case src.Git != nil && src.Files != nil:
		return fmt.Errorf("%w: give a git source or files, not both", ErrBadSource)
	case src.Git == nil && src.Files == nil:
		return fmt.Errorf("%w: no source", ErrBadSource)
	}
	if src.Git != nil {
		if src.Git.URL == "" {
			return fmt.Errorf("%w: git url is empty", ErrBadSource)
		}
		// A leading dash would be read by git as an option, not a location.
		if strings.HasPrefix(src.Git.URL, "-") || strings.HasPrefix(src.Git.Ref, "-") {
			return fmt.Errorf("%w: git url and ref must not start with '-'", ErrBadSource)
		}
		if src.Git.Checkout != "" {
			if err := CheckRef(src.Git.Checkout); err != nil {
				return err
			}
			// A checkout is routinely another's change, a pull request's:
			// it never lands over the working directory's own files.
			if src.Git.Dir == "" {
				return fmt.Errorf("%w: a checkout needs the profile's git dir, the directory inside the working directory it goes in", ErrBadSource)
			}
		}
		if err := checkDir(src.Git.Dir); err != nil {
			return err
		}
	}
	if src.Files != nil {
		return checkFiles(src.Files)
	}
	return nil
}

func (p *Provisioner) clone(ctx context.Context, dir string, g Git) error {
	if !p.AllowLocal && isLocal(g.URL) {
		return fmt.Errorf("%w: local git sources are not allowed", ErrBadSource)
	}
	timeout := p.CloneTimeout
	if timeout == 0 {
		timeout = DefaultCloneTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if g.Dir != "" {
		dir = filepath.Join(dir, g.Dir)
	}
	if g.Checkout != "" {
		// A ref that is not a branch or a tag, a pull request's head or a
		// commit, can't be cloned by name: it is fetched alone into an empty
		// repository and checked out detached.
		for _, args := range [][]string{
			{"init", "--quiet", dir},
			{"-C", dir, "remote", "add", "origin", "--", g.URL},
			{"-C", dir, "fetch", "--depth", "1", "--no-tags", "origin", "--", g.Checkout},
			{"-C", dir, "checkout", "--quiet", "--detach", "FETCH_HEAD"},
		} {
			if err := p.git(ctx, g.URL, "checkout "+g.Checkout+" of", args); err != nil {
				return err
			}
		}
		return nil
	}
	args := []string{"clone", "--depth", "1", "--no-tags"}
	if g.Ref != "" {
		args = append(args, "--branch", g.Ref)
	}
	args = append(args, "--", g.URL, dir)
	return p.git(ctx, g.URL, "clone", args)
}

// git runs one git command against location, its errors naming what and
// location without a password.
func (p *Provisioner) git(ctx context.Context, location, what string, args []string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	protocols := "https:ssh:git"
	if p.AllowLocal {
		protocols += ":file"
	}
	// No prompt for credentials (the clone would hang), and only the
	// transports named: git's external-command transport is never reachable.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL="+protocols)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		shown := redact(location)
		if ctx.Err() != nil {
			return fmt.Errorf("git %s %s: %w", what, shown, ctx.Err())
		}
		// git echoes the location it was given; keep a password out of the error.
		msg := strings.ReplaceAll(strings.TrimSpace(out.String()), location, shown)
		return fmt.Errorf("git %s %s: %w: %s", what, shown, err, msg)
	}
	return nil
}

// redact drops any password from the userinfo of a URL, for use in errors.
func redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = url.User(u.User.Username())
	return u.String()
}

// isLocal reports whether a git location is on this machine: a file:// URL or
// a path rather than a scheme or scp-style host.
func isLocal(url string) bool {
	if strings.HasPrefix(url, "file:") {
		return true
	}
	if strings.Contains(url, "://") {
		return false
	}
	// scp-style user@host:path has a colon before any slash.
	if i := strings.Index(url, ":"); i >= 0 && !strings.Contains(url[:i], "/") {
		return false
	}
	return true
}

func checkFiles(files map[string][]byte) error {
	if len(files) > MaxFiles {
		return fmt.Errorf("%w: %d files, at most %d", ErrBadSource, len(files), MaxFiles)
	}
	total := 0
	for name, content := range files {
		if err := checkPath(name); err != nil {
			return err
		}
		total += len(content)
		if total > MaxBytes {
			return fmt.Errorf("%w: files exceed %d bytes", ErrBadSource, MaxBytes)
		}
	}
	return nil
}

func writeFiles(dir string, files map[string][]byte) error {
	if err := checkFiles(files); err != nil {
		return err
	}
	for name, content := range files {
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		// O_EXCL: never write through something already there, which a
		// duplicate or case-folded path would otherwise do.
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
		_, werr := f.Write(content)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return fmt.Errorf("write %s: %w", name, werr)
		}
	}
	return nil
}

// checkPath accepts only a clean, relative, slash-separated path that stays
// inside the workdir.
func checkPath(name string) error {
	if name == "" || strings.Contains(name, `\`) || strings.ContainsRune(name, 0) {
		return fmt.Errorf("%w: file path %q", ErrBadSource, name)
	}
	if path.IsAbs(name) || path.Clean(name) != name || name == "." || strings.HasPrefix(name, "../") || name == ".." {
		return fmt.Errorf("%w: file path %q must be clean and relative", ErrBadSource, name)
	}
	return nil
}
