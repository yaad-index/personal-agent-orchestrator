package comm

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// NoticeLog keeps each person's notices in their operational folder and says
// which of them reach the person's chat (ADR-0148).
type NoticeLog interface {
	// Write adds the notice m to person's operational folder.
	Write(person string, m core.Message) error
	// ChatLevel is the least level of notice person's chat shows.
	ChatLevel(person string) core.NoticeLevel
	// Dir names person's operational folder, for the message that says it
	// is failing.
	Dir(person string) (string, error)
}

// SetNoticeLog gives the layer the people's operational folders (ADR-0148).
// Unset, no notice is written to a folder and every one goes to chat. Call it
// before the layer starts sending.
func (l *Layer) SetNoticeLog(n NoticeLog) { l.notices = n }

// shownFor is, for each notice being sent, whether each person it was decided
// for is shown it in chat: a notice is written to a person's folder once
// however many places it is sent from for them. A send forgets its notice when
// it is done.
type shownFor struct {
	mu sync.Mutex
	m  map[*core.Notice]map[string]bool
}

func (s *shownFor) get(n *core.Notice, person string) (shown, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	shown, ok = s.m[n][person]
	return shown, ok
}

func (s *shownFor) set(n *core.Notice, person string, shown bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[*core.Notice]map[string]bool{}
	}
	if s.m[n] == nil {
		s.m[n] = map[string]bool{}
	}
	s.m[n][person] = shown
}

// heldFromAnyone reports whether the notice n was kept from the chat of any
// person it was decided for, so it was filed in their folder.
func (s *shownFor) heldFromAnyone(n *core.Notice) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, shown := range s.m[n] {
		if !shown {
			return true
		}
	}
	return false
}

func (s *shownFor) forget(n *core.Notice) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, n)
}

// folderFailures are the people whose operational folder could not be written,
// each with the error and whether they have been told.
type folderFailures struct {
	mu sync.Mutex
	m  map[string]*folderFailure
}

type folderFailure struct {
	err  error
	told bool
}

func (f *folderFailures) fail(person string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.m == nil {
		f.m = map[string]*folderFailure{}
	}
	if e, ok := f.m[person]; ok {
		e.err = err
		return
	}
	f.m[person] = &folderFailure{err: err}
}

func (f *folderFailures) ok(person string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.m, person)
}

func (f *folderFailures) failing(person string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.m[person]
	return ok
}

// untold marks every failure not yet told as told, and returns them by person.
func (f *folderFailures) untold() map[string]error {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]error{}
	for p, e := range f.m {
		if !e.told {
			e.told = true
			out[p] = e.err
		}
	}
	return out
}

// chatWants writes the notice m to person's operational folder and reports
// whether their chat is shown it too: when its level is at or above their chat
// level, and whatever its level when the folder could not be written (ADR-0148
// point 6). A message that is no notice, or a layer with no folders, always
// goes to chat.
func (l *Layer) chatWants(person string, m core.Message) bool {
	if m.Notice == nil || l.notices == nil {
		return true
	}
	if shown, ok := l.shown.get(m.Notice, person); ok {
		return shown
	}
	shown := true
	if err := l.notices.Write(person, m); err != nil {
		if !l.folders.failing(person) {
			slog.Warn("could not write a notice to a person's operational folder; it goes to their chat", "user", person, "error", err)
		}
		l.folders.fail(person, err)
	} else {
		l.folders.ok(person)
		shown = m.Notice.Level >= l.notices.ChatLevel(person)
		if shown && l.policy != nil {
			shown = l.policy.allow(person, m, time.Now())
		}
	}
	l.shown.set(m.Notice, person, shown)
	return shown
}

// heldBack reports whether the notice m is kept from person's chat, deciding
// it as chatWants does if it is not yet decided.
func (l *Layer) heldBack(person string, m core.Message, purpose deliveryPurpose) bool {
	return purpose == notificationChannel && !l.chatWants(person, m)
}

// unownedWants reports whether the channels no one owns, such as the local
// channel, are shown the notice m: they are the node owner's (ADR-0078), so
// they follow the owner's chat level, and the notice is kept in the owner's
// folder. With no owner known they show every notice.
func (l *Layer) unownedWants(m core.Message, purpose deliveryPurpose) bool {
	return l.localPerson == "" || !l.heldBack(l.localPerson, m, purpose)
}

// sent ends the send of m: the notice's decisions are forgotten, and each
// person whose folder has started to fail is told.
func (l *Layer) sent(ctx context.Context, agent string, m core.Message) {
	if m.Notice != nil {
		l.shown.forget(m.Notice)
	}
	l.tellFolderFailing(ctx, agent)
}

// tellFolderFailing tells each person whose operational folder has started to
// fail, once until it works again, on their notification channel.
func (l *Layer) tellFolderFailing(ctx context.Context, agent string) {
	failed := l.folders.untold()
	people := make([]string, 0, len(failed))
	for p := range failed {
		people = append(people, p)
	}
	slices.Sort(people)
	for _, person := range people {
		dir, _ := l.notices.Dir(person)
		m := core.Message{Sender: core.Pao, Kind: core.MessageSystemEvent,
			Text: fmt.Sprintf("pao cannot write to your operational folder %s: %v. Every notice comes to this chat, whatever its level, until it can.", dir, failed[person])}
		var targets []target
		if t, ok := l.reachTarget(person, agent, m, notificationChannel); ok {
			targets = append(targets, t)
		}
		// The node owner reads the channels no one owns too.
		if person == l.localPerson {
			targets = append(targets, l.unowned(agent)...)
		}
		if len(targets) == 0 {
			continue
		}
		stored, err := l.store.Add(m)
		if err == nil {
			err = l.sendRouted(ctx, stored, outRoute{targets: targets})
		}
		if err != nil {
			slog.Warn("could not tell a person their operational folder is failing", "user", person, "error", err)
		}
	}
}
