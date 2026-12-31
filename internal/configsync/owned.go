package configsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ownedName is the record, in a working tree's git common directory, of the
// files pao wrote on its own and has not committed yet: for each, the content
// it wrote and the message to commit it with. Sync commits a file it lists
// only while the file still holds exactly that content, so an edit made by
// hand is never committed for pao.
const ownedName = "pao-owned.json"

// ErrUnrecorded marks a commitErr from Own that came before the write was
// recorded (git unreadable, the folder busy, the record not saved). A sync
// commits only a recorded write, so this one is left for the operator.
var ErrUnrecorded = errors.New("pao's write was not recorded for a later sync to commit")

// ErrStagedByHand marks a commitErr from Own for a file whose staged version
// pao did not write. The write is recorded, but a sync refuses the folder,
// and commits it, only once that version is unstaged or committed by hand.
var ErrStagedByHand = errors.New("a version is staged that pao did not write, so the change was not committed")

// ErrChangedByHand marks a commitErr from Own for a tracked file that held a
// change made by hand and not committed when pao wrote it. pao's write is made
// from what the file held, so it carries that change: it is written but
// neither recorded nor committed, and the operator commits or reverts it.
var ErrChangedByHand = errors.New("the file held a change made by hand that is not committed, which pao's write keeps, so the write was not committed")

// ownedEntry is one file pao wrote on its own.
type ownedEntry struct {
	Sum     string `json:"sum"`     // sha256 of the content pao wrote
	Message string `json:"message"` // the commit message for it
	// Earlier are the sums of pao's earlier writes of the file, made since
	// its last commit and possibly staged by a commit that then failed: the
	// index may hold one of them, and that is still pao's.
	Earlier []string `json:"earlier,omitempty"`
	// Created is set when pao's write created the file, untracked until
	// committed, and Base is the commit checked out then (empty on a branch
	// with no commits yet). Only such a file, still holding pao's content
	// and with no commit to its path since Base, is pao's to commit while
	// it is untracked: any other untracked file the operator keeps out of
	// the repository, a removal of the file committed by hand included.
	Created bool   `json:"created,omitempty"`
	Base    string `json:"base,omitempty"`
}

// knows reports whether s is the sum of this write or an earlier one.
func (e ownedEntry) knows(s string) bool {
	return s == e.Sum || slices.Contains(e.Earlier, s)
}

// Own writes a file pao writes on its own, such as the managed file
// (ADR-0055), and on a git-sourced folder commits and pushes it as an agent's
// write is (ADR-0140 point 8). content is what write writes to file. On a
// folder not in git, write is all that runs. Otherwise the folder's lock is
// held from before the write to the push, so a sync never sees the write
// uncommitted, and the write is recorded first, so a commit that fails (or a
// node stopped between the write and its commit) is made by the next sync.
//
// The error is the write's. A commit that failed, or could not be tried
// (git unreadable, the folder busy), is commitErr, with the write in place.
// A commitErr that wraps ErrUnrecorded failed before the write was recorded,
// so no sync commits it: the operator commits or reverts it by hand, as for
// one that wraps ErrChangedByHand, written over a change made by hand. One that
// wraps ErrStagedByHand or ErrPinned is recorded, but no sync commits it
// until the operator unstages that version or the folder is on a branch.
func (w Writes) Own(ctx context.Context, file string, content []byte, message string, write func() error) (done []Committed, commitErr, err error) {
	// The write is pao's own state changing, so git never stops it: when
	// git cannot be read, or the folder stays busy, it is written anyway and
	// the commit is what failed.
	trees, err := w.trees(ctx, []string{file})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnrecorded, err), write()
	}
	if len(trees) == 0 {
		return nil, nil, write()
	}
	t := trees[0]
	unlock, err := w.lockDir(ctx, t.top)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnrecorded, err), write()
	}
	defer unlock()
	path := filepath.Join(t.top, filepath.FromSlash(t.rels[0]))
	// A file there already but untracked is kept out of the repository by
	// the operator, as an agent's write leaves it (ADR-0140 point 3): write
	// it, and neither record nor commit it. One pao created itself, whose
	// commit failed before staging it, is still pao's while it holds what
	// pao wrote and no commit has touched its path since.
	created, base, local, err := w.creation(ctx, t.top, t.rels[0], path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnrecorded, err), write()
	}
	if local {
		// Whatever was recorded for it is no longer pao's to commit.
		_ = w.record(ctx, t.top, func(m map[string]ownedEntry) { delete(m, path) })
		return nil, nil, write()
	}
	// A tracked file holding an uncommitted change made by hand: pao's write
	// is made from what the file holds, so committing it would publish that
	// change under pao's name (ADR-0140 point 8). Write it, and neither
	// record nor commit it.
	if hand, err := w.changedByHand(ctx, t.top, t.rels[0], path); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnrecorded, err), write()
	} else if hand {
		_ = w.record(ctx, t.top, func(m map[string]ownedEntry) { delete(m, path) })
		return nil, fmt.Errorf("%s: %s: %w", t.top, t.rels[0], ErrChangedByHand), write()
	}
	entry := ownedEntry{Sum: sum(content), Message: message, Created: created, Base: base}
	var prev ownedEntry
	var hadPrev bool
	if err := w.record(ctx, t.top, func(m map[string]ownedEntry) {
		prev, hadPrev = m[path]
		if hadPrev {
			for _, s := range append(slices.Clone(prev.Earlier), prev.Sum) {
				if s != entry.Sum && !slices.Contains(entry.Earlier, s) {
					entry.Earlier = append(entry.Earlier, s)
				}
			}
		}
		m[path] = entry
	}); err != nil {
		return nil, fmt.Errorf("%w: record pao's write of %s: %w", ErrUnrecorded, path, err), write()
	}
	if err := write(); err != nil {
		// A write can fail before it replaces the file or after. Keep the
		// entry for what is on disk: this write's when it landed, else an
		// earlier write of pao's still left for a sync to commit.
		_ = w.record(ctx, t.top, func(m map[string]ownedEntry) {
			switch s, ok := regularSum(path); {
			case ok && s == entry.Sum:
				m[path] = entry
			case hadPrev:
				m[path] = prev
			default:
				delete(m, path)
			}
		})
		return nil, nil, err
	}
	// Committing stages the file over the index, so a version staged by
	// hand would be lost: leave the write and its record for a sync, which
	// refuses such a version as an uncommitted change.
	if own, err := w.indexIsOwn(ctx, t.top, t.rels[0], entry); err != nil {
		return nil, fmt.Errorf("%s: %w", t.top, err), nil
	} else if !own {
		return nil, fmt.Errorf("%s: %s: %w", t.top, t.rels[0], ErrStagedByHand), nil
	}
	// The bytes recorded, not the file as it is by the time git reads it: an
	// edit made after the write stays uncommitted.
	c, ok, cerr := w.commitBlobs(ctx, t.top, []blob{{rel: t.rels[0], content: content}}, message, true)
	if cerr != nil {
		return nil, fmt.Errorf("%s: %w", t.top, cerr), nil
	}
	// Committed, or nothing to commit (the file was written as it was, or
	// git ignores it): either way nothing is left for a sync to commit.
	_ = w.record(ctx, t.top, func(m map[string]ownedEntry) { delete(m, path) })
	if ok {
		done = append(done, c)
	}
	return done, nil, nil
}

// creation reads, before pao writes the file at path (rel in the working tree
// at top), whether the write creates it as a new file of pao's, and from which
// commit, or whether it is an untracked file of the operator's (local), which
// pao writes but never records or commits.
func (w Writes) creation(ctx context.Context, top, rel, path string) (created bool, base string, local bool, err error) {
	_, err = os.Lstat(path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, "", false, err
	}
	out, err := w.run(ctx, top, nil, "ls-files", "-z", "--", rel)
	if err != nil {
		return false, "", false, err
	}
	tracked := out != ""
	m, err := w.owned(ctx, top)
	if err != nil {
		return false, "", false, err
	}
	prev, recorded := m[path]
	switch {
	case !exists && !tracked:
		// pao creates it now.
		base, err := w.head(ctx, top)
		return err == nil, base, false, err
	case !tracked:
		// There already and untracked: pao's only if pao created it.
		own, err := w.stillCreated(ctx, top, rel, path, prev, recorded)
		return own, prev.Base, !own, err
	default:
		// Tracked, or staged (a new file of pao's whose commit failed
		// after staging it stays pao's new file).
		return recorded && prev.Created, prev.Base, false, nil
	}
}

// changedByHand reports whether rel, a file in git's index in the working tree
// at top (at path), holds in the working tree a change from its staged version
// that is not one of pao's own writes of it, recorded and not committed yet:
// a change made by hand. An untracked file is creation's to judge.
func (w Writes) changedByHand(ctx context.Context, top, rel, path string) (bool, error) {
	out, err := w.run(ctx, top, nil, "ls-files", "-z", "--", rel)
	if err != nil || out == "" {
		return false, err
	}
	// Content, mode or a removal: whatever git would show as unstaged.
	out, err = w.run(ctx, top, nil, "diff", "--no-ext-diff", "--name-only", "-z", "--", rel)
	if err != nil || out == "" {
		return false, err
	}
	m, err := w.owned(ctx, top)
	if err != nil {
		return false, err
	}
	e, recorded := m[path]
	s, ok := regularSum(path)
	return !recorded || !ok || !e.knows(s), nil
}

// stillCreated reports whether the untracked file at path is one pao created:
// recorded as created, holding one of pao's writes of it, and with no commit
// to rel since pao created it (such as one removing it from the repository).
func (w Writes) stillCreated(ctx context.Context, top, rel, path string, e ownedEntry, recorded bool) (bool, error) {
	if !recorded || !e.Created {
		return false, nil
	}
	if s, ok := regularSum(path); !ok || !e.knows(s) {
		return false, nil
	}
	touched, err := w.touchedSince(ctx, top, rel, e.Base)
	return !touched, err
}

// head is the commit checked out in the working tree at top, empty on a
// branch with no commits yet.
func (w Writes) head(ctx context.Context, top string) (string, error) {
	if _, err := w.run(ctx, top, nil, "symbolic-ref", "-q", "HEAD"); err == nil {
		// On a branch: no commit is a branch with none yet.
		if c, err := w.run(ctx, top, nil, "rev-parse", "-q", "--verify", "HEAD^{commit}"); err == nil {
			return c, nil
		}
		return "", nil
	}
	return w.run(ctx, top, nil, "rev-parse", "--verify", "HEAD^{commit}")
}

// touchedSince reports whether a commit checked out in the working tree at
// top, made since base (since the start when base is empty), changes rel. A
// base git no longer knows counts as touched.
func (w Writes) touchedSince(ctx context.Context, top, rel, base string) (bool, error) {
	head, err := w.head(ctx, top)
	if err != nil || head == "" {
		return false, err // no commits at all
	}
	rng := head
	if base != "" {
		if _, err := w.run(ctx, top, nil, "cat-file", "-e", base+"^{commit}"); err != nil {
			return true, nil
		}
		rng = base + ".." + head
	}
	out, err := w.run(ctx, top, nil, "rev-list", "-1", rng, "--", rel)
	if err != nil {
		return false, err
	}
	return out != "", nil
}

// regularSum is the sha256 of the file at path, false when it is not a
// regular file that is not executable, as pao writes it, or cannot be read.
func regularSum(path string) (string, bool) {
	// Only a regular file is what pao wrote: a symlink put in its place
	// would be committed as the link, not the bytes it points to. pao never
	// writes one executable, so an executable bit set by hand would be
	// committed as mode 100755 under pao's name.
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 != 0 {
		return "", false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return sum(b), true
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func (w Writes) ownedPath(ctx context.Context, top string) (string, error) {
	dir, err := w.run(ctx, top, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ownedName), nil
}

func (w Writes) owned(ctx context.Context, top string) (map[string]ownedEntry, error) {
	path, err := w.ownedPath(ctx, top)
	if err != nil {
		return nil, err
	}
	m := map[string]ownedEntry{}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return m, nil
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if m == nil {
		// "null" decodes to no map at all, which a change could not fill.
		return nil, fmt.Errorf("%s: not a record of pao's writes", path)
	}
	return m, nil
}

// record changes the record of pao's own writes. The folder's lock is held.
func (w Writes) record(ctx context.Context, top string, change func(map[string]ownedEntry)) error {
	m, err := w.owned(ctx, top)
	if err != nil {
		return err
	}
	change(m)
	path, err := w.ownedPath(ctx, top)
	if err != nil {
		return err
	}
	if len(m) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// commitOwned commits, without pushing, the uncommitted changes in the
// working tree at top that pao made on its own and that still hold exactly
// what pao wrote, as one commit. Any other uncommitted change is left for
// clean to refuse. The folder's lock is held and a branch is checked out.
func (w Writes) commitOwned(ctx context.Context, top string) (string, error) {
	m, err := w.owned(ctx, top)
	if err != nil || len(m) == 0 {
		return "", err
	}
	// Untracked files count: a file pao created whose commit failed
	// before it was staged is untracked, and still pao's to commit.
	// Raw: an unstaged change to a tracked file is " M path", and that
	// leading space must stay for the path to start at the fourth byte.
	out, err := w.runRaw(ctx, top, nil, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	dirty := map[string]bool{}
	staged := map[string]bool{}
	untracked := map[string]bool{}
	source := false
	for _, e := range strings.Split(out, "\x00") {
		// "XY path"; a rename's or copy's source follows as a bare path,
		// with no "XY ", and is skipped. X is the index against HEAD: a
		// space when nothing is staged, "?" when the file is untracked.
		if source {
			source = false
			continue
		}
		if len(e) > 3 {
			source = strings.ContainsAny(e[:2], "RC")
			p := filepath.Join(top, filepath.FromSlash(e[3:]))
			dirty[p] = true
			if e[0] == '?' {
				untracked[p] = true
			} else if e[0] != ' ' {
				staged[p] = true
			}
		}
	}
	var files []blob
	var msgs []string
	stale := map[string]bool{}
	for _, path := range slices.Sorted(maps.Keys(m)) {
		if !strings.HasPrefix(path, top+string(filepath.Separator)) {
			continue // another worktree of the repository
		}
		if !dirty[path] {
			stale[path] = true // committed since, or discarded
			continue
		}
		rel, err := filepath.Rel(top, path)
		if err != nil {
			continue
		}
		// Read once and committed as read: changed or replaced by hand
		// since (a symlink in its place included), it is not pao's to
		// commit, and an edit made after this read stays uncommitted.
		b, ok := ownBlob(path, rel, m[path].Sum)
		if !ok {
			continue
		}
		// An untracked file is pao's only if pao created it and no commit
		// has touched it since; any other is the operator's (a removal
		// committed by hand included), and no longer pao's to commit.
		if untracked[path] {
			own, err := w.stillCreated(ctx, top, filepath.ToSlash(rel), path, m[path], true)
			if err != nil {
				return "", err
			}
			if !own {
				stale[path] = true
				continue
			}
		}
		// Committing stages the file over the index, so a version staged
		// by hand would be lost: what is staged must be one pao wrote.
		if staged[path] && !w.stagedIsOwn(ctx, top, filepath.ToSlash(rel), m[path]) {
			continue
		}
		files = append(files, b)
		if !slices.Contains(msgs, m[path].Message) {
			msgs = append(msgs, m[path].Message)
		}
		stale[path] = true
	}
	var commit string
	if len(files) > 0 {
		c, ok, err := w.commitBlobs(ctx, top, files, ownMessage(msgs), false)
		if err != nil {
			return "", fmt.Errorf("committing pao's own changes failed: %w", err)
		}
		if ok {
			commit = c.Commit
		}
	}
	if len(stale) > 0 {
		if err := w.record(ctx, top, func(m map[string]ownedEntry) {
			for p := range stale {
				delete(m, p)
			}
		}); err != nil {
			return commit, err
		}
	}
	return commit, nil
}

// indexIsOwn reports whether the index holds nothing staged for rel, or one
// of pao's writes of it.
func (w Writes) indexIsOwn(ctx context.Context, top, rel string, e ownedEntry) (bool, error) {
	// Raw: "XY path", and X is a space when nothing is staged.
	out, err := w.runRaw(ctx, top, nil, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--", rel)
	if err != nil {
		return false, err
	}
	for _, s := range strings.Split(out, "\x00") {
		if len(s) > 3 && s[0] != ' ' && s[0] != '?' {
			return w.stagedIsOwn(ctx, top, rel, e), nil
		}
	}
	return true, nil
}

// stagedIsOwn reports whether the index holds, for rel, a regular file that
// is not executable with the content of one of pao's writes of it.
func (w Writes) stagedIsOwn(ctx context.Context, top, rel string, e ownedEntry) bool {
	out, err := w.run(ctx, top, nil, "ls-files", "--stage", "-z", "--", rel)
	if err != nil {
		return false
	}
	// "mode blob stage\tpath"; none for a deletion staged by hand, more
	// than one for a conflict. pao never writes an executable file, so
	// 100755 is a mode change staged by hand.
	entries := strings.Split(strings.TrimRight(out, "\x00"), "\x00")
	if len(entries) != 1 {
		return false
	}
	f := strings.Fields(entries[0])
	if len(f) < 3 || f[0] != "100644" || f[2] != "0" {
		return false
	}
	b, err := w.runRaw(ctx, top, nil, "cat-file", "blob", f[1])
	if err != nil {
		return false
	}
	return e.knows(sum([]byte(b)))
}

// ownMessage is one commit message for several of pao's writes: the one
// message, or their subjects as the body under a subject of its own.
func ownMessage(msgs []string) string {
	if len(msgs) == 1 {
		return msgs[0]
	}
	var b strings.Builder
	b.WriteString("pao: its own configuration writes, committed by sync\n")
	for _, m := range msgs {
		subject, _, _ := strings.Cut(m, "\n")
		b.WriteString("\n- " + subject)
	}
	return b.String()
}
