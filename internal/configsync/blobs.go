package configsync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// blob is one file of pao's own write to commit: its path relative to the
// working tree's top and the exact bytes pao wrote, checked against the
// record.
type blob struct {
	rel     string
	content []byte
}

// errBranchMoved is a commit of pao's own write that found its branch moved
// by another commit while it was made. pao's commit is dropped, the other
// commit kept, and the write left uncommitted.
var errBranchMoved = errors.New("the branch moved while pao committed its own write, so pao's commit was dropped")

// commitBlobs commits files, as their recorded bytes and mode 100644, on the
// branch checked out in the working tree at top, with message, and pushes the
// commit when push is set. The commit is built in an index of its own from
// the checked-out commit and these blobs, never from the working tree, so an
// edit made to a file after pao checked it (an editor saving between the
// check and the commit) is never committed for pao: it stays an uncommitted
// change. The working tree's own index changes only for these files, which
// hold what is committed, so anything else staged stays staged. A file
// git ignores is left out. ok is false when there is nothing to commit.
// Each file is staged in the working tree's index before the commit, so a
// commit that fails leaves pao's version staged, as git add would.
func (w Writes) commitBlobs(ctx context.Context, top string, files []blob, message string, push bool) (c Committed, ok bool, err error) {
	ref, err := w.run(ctx, top, nil, "symbolic-ref", "-q", "HEAD")
	branch, onBranch := strings.CutPrefix(ref, "refs/heads/")
	if err != nil || !onBranch {
		return Committed{}, false, fmt.Errorf("%w, so the change was not committed", ErrPinned)
	}
	base, err := w.head(ctx, top)
	if err != nil {
		return Committed{}, false, err
	}
	gitDir, err := w.run(ctx, top, nil, "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return Committed{}, false, err
	}
	f, err := os.CreateTemp(gitDir, "pao-index-")
	if err != nil {
		return Committed{}, false, err
	}
	index := f.Name()
	_ = f.Close()
	// git refuses an empty file as an index; read-tree writes a new one.
	_ = os.Remove(index)
	defer func() { _ = os.Remove(index) }()
	env := []string{"GIT_INDEX_FILE=" + index}
	if base == "" {
		_, err = w.run(ctx, top, env, "read-tree", "--empty")
	} else {
		_, err = w.run(ctx, top, env, "read-tree", base)
	}
	if err != nil {
		return Committed{}, false, err
	}
	var rels []string
	for _, b := range files {
		// check-ignore exits 0 for an ignored path; a tracked one is
		// never reported as ignored.
		if _, err := w.run(ctx, top, nil, "check-ignore", "-q", "--", b.rel); err == nil {
			continue
		}
		// The recorded bytes as they are, with no filter between.
		out, err := w.runInput(ctx, top, nil, b.content, "hash-object", "-w", "--no-filters", "--stdin")
		if err != nil {
			return Committed{}, false, err
		}
		info := "100644," + strings.TrimSpace(out) + "," + b.rel
		// Staged in the working tree's index too, as git add would, before
		// the commit: a commit that then fails (a refusing hook) leaves
		// pao's version staged, and once it is made the index matches it.
		// Only this file's entry changes there.
		if _, err := w.run(ctx, top, nil, "update-index", "--add", "--cacheinfo", info); err != nil {
			return Committed{}, false, err
		}
		if _, err := w.run(ctx, top, env, "update-index", "--add", "--cacheinfo", info); err != nil {
			return Committed{}, false, err
		}
		rels = append(rels, b.rel)
	}
	if len(rels) == 0 {
		return Committed{}, false, nil
	}
	if _, err := w.run(ctx, top, env, "diff", "--cached", "--quiet"); err == nil {
		return Committed{}, false, nil // nothing to commit
	}
	// git commit, not commit-tree, so the folder's hooks still run. With no
	// paths it commits the index it is given as it is.
	if _, err := w.run(ctx, top, append(env, w.identity(ctx, top)...), "commit", "-q", "-m", message); err != nil {
		return Committed{}, false, err
	}
	head, err := w.run(ctx, top, nil, "rev-parse", "HEAD")
	if err != nil {
		return Committed{}, false, err
	}
	// A commit made by hand while this one was built is its parent now, and
	// this commit's tree would undo it: drop this commit, keep that one.
	parent, _ := w.run(ctx, top, nil, "rev-parse", "-q", "--verify", head+"^1")
	if parent != base {
		if parent != "" {
			_, _ = w.run(ctx, top, nil, "update-ref", "refs/heads/"+branch, parent, head)
		}
		return Committed{}, false, errBranchMoved
	}
	return w.publish(ctx, top, branch, head, push), true, nil
}

// ownBlob reads the file at path, rel in its working tree, as one of pao's
// writes to commit: a regular file, not executable, holding exactly the
// content whose sum is want. ok is false for anything else.
func ownBlob(path, rel, want string) (blob, bool) {
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 != 0 {
		return blob{}, false
	}
	b, err := os.ReadFile(path)
	if err != nil || sum(b) != want {
		return blob{}, false
	}
	return blob{rel: filepath.ToSlash(rel), content: b}, true
}
