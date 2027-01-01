package core

import "fmt"

// NoticeLevel is how much a notice of pao's matters to the person it is for
// (ADR-0148 point 1). Each person's chat shows only the notices at or above
// their chat level; their operational folder keeps every one.
type NoticeLevel int

// The notice levels, least first. The zero value is info.
const (
	NoticeInfo NoticeLevel = iota
	NoticeWarn
	NoticeError
)

// DefaultChatLevel is the chat level of a person who set none (ADR-0148 point
// 3): warn, so info lives only in their operational folder.
const DefaultChatLevel = NoticeWarn

// NoticeLevels are the levels' names, least first.
var NoticeLevels = []string{"info", "warn", "error"}

func (l NoticeLevel) String() string {
	if l >= NoticeInfo && int(l) < len(NoticeLevels) {
		return NoticeLevels[l]
	}
	return fmt.Sprintf("level(%d)", int(l))
}

// MarshalText writes the level by its name.
func (l NoticeLevel) MarshalText() ([]byte, error) { return []byte(l.String()), nil }

// UnmarshalText reads a level by its name.
func (l *NoticeLevel) UnmarshalText(b []byte) error {
	v, err := ParseNoticeLevel(string(b))
	if err != nil {
		return err
	}
	*l = v
	return nil
}

// ParseNoticeLevel reads a level by its name; "" is info, the default.
func ParseNoticeLevel(s string) (NoticeLevel, error) {
	if s == "" {
		return NoticeInfo, nil
	}
	for i, n := range NoticeLevels {
		if n == s {
			return NoticeLevel(i), nil
		}
	}
	return 0, fmt.Errorf("notice level %q is not info, warn or error", s)
}

// The kinds of notice pao sends a person, each with its level in
// NoticeKindLevels. A new kind of notice is added here, with its level.
const (
	NoticeTaskPickedUp         = "task-picked-up"
	NoticeTaskStatus           = "task-status"
	NoticeTaskDone             = "task-done"
	NoticeTaskComment          = "task-comment"
	NoticeTaskEdited           = "task-edited"
	NoticeTaskCanceled         = "task-canceled"
	NoticeTaskBlocked          = "task-blocked"
	NoticeTaskWaiting          = "task-waiting"
	NoticeTaskTakenBack        = "task-taken-back"
	NoticeTaskRetried          = "task-retried"
	NoticeTaskFailed           = "task-failed"
	NoticeTaskPaused           = "task-paused"
	NoticeTriggerFailed        = "trigger-failed"
	NoticeReminder             = "reminder"
	NoticeBudgetUnknown        = "budget-unreadable"
	NoticeRestart              = "restart"
	NoticeUpdate               = "update"
	NoticeUpdateFailed         = "update-failed"
	NoticeConfigRefused        = "config-refused"
	NoticeAgent                = "agent"
	NoticeAgentFailed          = "agent-failed"
	NoticeConfigReloaded       = "config-reloaded"
	NoticeSecretRefused        = "secret-refused"
	NoticeLoginExpiring        = "login-expiring"
	NoticeLoginFailed          = "login-failed"
	NoticeNodeChange           = "node-change"
	NoticeNodeChangeFailed     = "node-change-failed"
	NoticeMountLeftovers       = "mount-leftovers"
	NoticeRestartPending       = "restart-pending"
	NoticeSharedLoginWithdrawn = "shared-login-withdrawn"
	NoticeNode                 = "node"
)

// NoticeKindLevels is each kind's level. docs/notices.md lists the same.
var NoticeKindLevels = map[string]NoticeLevel{
	NoticeTaskPickedUp:         NoticeInfo,
	NoticeTaskStatus:           NoticeInfo,
	NoticeTaskDone:             NoticeInfo,
	NoticeTaskComment:          NoticeInfo,
	NoticeTaskEdited:           NoticeInfo,
	NoticeTaskCanceled:         NoticeInfo,
	NoticeRestart:              NoticeInfo,
	NoticeUpdate:               NoticeInfo,
	NoticeAgent:                NoticeInfo,
	NoticeConfigReloaded:       NoticeInfo,
	NoticeNode:                 NoticeInfo,
	NoticeSecretRefused:        NoticeWarn,
	NoticeLoginExpiring:        NoticeWarn,
	NoticeNodeChange:           NoticeWarn,
	NoticeMountLeftovers:       NoticeWarn,
	NoticeRestartPending:       NoticeWarn,
	NoticeSharedLoginWithdrawn: NoticeWarn,
	NoticeTaskBlocked:          NoticeWarn,
	NoticeTaskWaiting:          NoticeWarn,
	NoticeTaskTakenBack:        NoticeWarn,
	NoticeTaskRetried:          NoticeWarn,
	NoticeTaskPaused:           NoticeWarn,
	NoticeBudgetUnknown:        NoticeWarn,
	NoticeReminder:             NoticeWarn,
	NoticeTriggerFailed:        NoticeWarn,
	NoticeLoginFailed:          NoticeError,
	NoticeNodeChangeFailed:     NoticeError,
	NoticeTaskFailed:           NoticeError,
	NoticeConfigRefused:        NoticeError,
	NoticeUpdateFailed:         NoticeError,
	NoticeAgentFailed:          NoticeError,
}

// Notice is what a notice of pao's is about, beside its text: its level, its
// kind, and the task, trigger, agent and owner it concerns, where it has one.
type Notice struct {
	Actor   string `json:"actor,omitempty"` // Agent that acted, which can differ from the task assignee.
	Level   NoticeLevel
	Kind    string
	Task    string
	Title   string
	Trigger string
	Agent   string
	Owner   string
}

// NewNotice is a notice of kind at the kind's level. A kind not listed in
// NoticeKindLevels is info.
func NewNotice(kind string) *Notice {
	return &Notice{Kind: kind, Level: NoticeKindLevels[kind]}
}
