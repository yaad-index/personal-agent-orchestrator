package apitypes

import "time"

// SubjectJSON is a human subject as the operator sees it.
type SubjectJSON struct {
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	Operator bool      `json:"operator,omitempty"`
	// Permission is the base channel. Empty overrides follow it.
	Permission           string `json:"permission,omitempty"`
	NotificationChannel  string `json:"notification_channel,omitempty"`
	PermissionAskChannel string `json:"permission_ask_channel,omitempty"`
	// ChatLevel is the least level of pao's notices shown in the subject's
	// chat (ADR-0148): info, warn or error. Every notice is also written to
	// OperationalDir, whatever its level.
	ChatLevel      string `json:"chat_level"`
	OperationalDir string `json:"operational_dir,omitempty"`
	// Reaches is the effective base channel (ADR-0081):
	// the permission channel while it is one of theirs, otherwise the first
	// of theirs, privately; empty for none.
	Reaches string `json:"reaches,omitempty"`
	// Tags are the tags the subject carries (ADR-0068 point 2).
	Tags []string `json:"tags,omitempty"`
	// Skills is the subject's own skills source (ADR-0070 point 1), empty
	// for none.
	Skills string `json:"skills,omitempty"`
}

// TagChangeJSON adds and removes tags in one change (ADR-0068 point 7).
type TagChangeJSON struct {
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// TagsJSON is the tags a subject or an agent carries after a change.
type TagsJSON struct {
	Tags []string `json:"tags"`
}

// ChatLevelJSON is a subject's chat level: info, warn or error; "" clears it
// to the default, warn.
type ChatLevelJSON struct {
	Level string `json:"level"`
}

// SkillsSourceJSON is a subject's own skills source, "" for none.
type SkillsSourceJSON struct {
	Skills string `json:"skills"`
}

// BindingJSON ties one (provider, per-sender id) pair to a subject. A sender
// id is the platform connection's, so it is bound on the provider whichever of
// its channels it writes in (ADR-0058 point 1).
type BindingJSON struct {
	// Channel is the provider's name; the field keeps its wire name.
	Channel string `json:"channel"`
	Sender  string `json:"sender"`
	Subject string `json:"subject"`
}

// InvitationJSON is an outstanding invitation. Secret is set only in the answer
// to issuing it, the one time it is shown.
type InvitationJSON struct {
	ID      string    `json:"id"`
	Subject string    `json:"subject"`
	Expires time.Time `json:"expires"`
	Secret  string    `json:"secret,omitempty"`
}
