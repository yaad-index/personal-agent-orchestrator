package comm

import (
	"fmt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"strings"
	"sync"
	"time"
)

type noticePolicy struct {
	mu         sync.Mutex
	start, end int
	limit      uint
	people     map[string]*noticeMinute
}
type noticeMinute struct {
	minute int64
	seen   map[noticeKey]bool
}
type noticeKey struct {
	notice core.Notice
	text   string
}

// SetNoticePolicy configures chat suppression before the layer starts.
func (l *Layer) SetNoticePolicy(hours string, limit uint) error {
	p := &noticePolicy{limit: limit, people: make(map[string]*noticeMinute)}
	if hours != "" {
		a, b, _ := strings.Cut(hours, "-")
		start, e1 := time.Parse("15:04", a)
		end, e2 := time.Parse("15:04", b)
		if e1 != nil || e2 != nil || start.Equal(end) {
			return fmt.Errorf("notice_quiet_hours needs distinct HH:MM-HH:MM endpoints")
		}
		p.start = start.Hour()*60 + start.Minute()
		p.end = end.Hour()*60 + end.Minute()
	}
	l.policy = p
	return nil
}

func (p *noticePolicy) allow(person string, m core.Message, now time.Time) bool {
	t := now.Hour()*60 + now.Minute()
	if p.start < p.end && t >= p.start && t < p.end || p.start > p.end && (t >= p.start || t < p.end) {
		return false
	}
	if p.limit == 0 {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	minute := now.Unix() / 60
	w := p.people[person]
	if w == nil || w.minute != minute {
		w = &noticeMinute{minute: minute, seen: make(map[noticeKey]bool)}
		p.people[person] = w
	}
	key := noticeKey{*m.Notice, m.Text}
	if w.seen[key] || uint(len(w.seen)) >= p.limit {
		return false
	}
	w.seen[key] = true
	return true
}
