package comm

import (
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

type noticePolicy struct {
	mu         sync.Mutex
	start, end int
	limit      uint
	minute     int64
	people     map[string]*noticeMinute
}
type noticeMinute struct {
	seen map[noticeKey]bool
}
type noticeKey struct {
	notice core.Notice
	text   string
}

// SetNoticePolicy configures chat suppression before the layer starts.
func (l *Layer) SetNoticePolicy(hours string, limit uint) error {
	p := &noticePolicy{limit: limit, people: make(map[string]*noticeMinute)}
	var err error
	p.start, p.end, err = config.QuietMinutes(hours)
	if err != nil {
		return err
	}
	l.policy = p
	return nil
}

func (p *noticePolicy) allow(person string, m core.Message, now time.Time) bool {
	if m.Notice.Level >= core.NoticeWarn {
		return true
	}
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
	if p.minute != minute {
		clear(p.people)
		p.minute = minute
	}
	w := p.people[person]
	if w == nil {
		w = &noticeMinute{seen: make(map[noticeKey]bool)}
		p.people[person] = w
	}
	key := noticeKey{*m.Notice, m.Text}
	if w.seen[key] || uint(len(w.seen)) >= p.limit {
		return false
	}
	w.seen[key] = true
	return true
}
