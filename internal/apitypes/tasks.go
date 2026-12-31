package apitypes

import "github.com/yaad-index/personal-agent-orchestrator/internal/task"

// TaskJSON is a task and the folder it is kept in.
type TaskJSON struct {
	task.Task
	Folder string `json:"folder"`
	// Stalled says the agent working it has gone quiet.
	Stalled bool `json:"stalled,omitempty"`
}

// NewTaskJSON is a request to create a task.
type NewTaskJSON struct {
	OutputChannel string           `json:"output_channel,omitempty"`
	Title         string           `json:"title"`
	Description   string           `json:"description"`
	Done          string           `json:"done"`
	How           string           `json:"how,omitempty"`
	Profile       string           `json:"profile,omitempty"`
	Tags          []string         `json:"tags"`
	Parent        string           `json:"parent,omitempty"`
	Attachments   task.Attachments `json:"attachments,omitzero"`
	StillAsk      bool             `json:"still_ask,omitempty"`
	// Priority is one of the node's priorities; empty is its default
	// (ADR-0113).
	Priority string `json:"priority,omitempty"`
	// Draft records it without dispatching it until it is promoted
	// (ADR-0115).
	Draft bool `json:"draft,omitempty"`
}

// PriorityTaskJSON is a change of a task's priority.
type PriorityTaskJSON struct {
	Priority string `json:"priority"`
}

// CommentTaskJSON is a comment on a task.
type CommentTaskJSON struct {
	Comment string `json:"comment"`
}

// EditTaskJSON is an edit to a task's text: each field present replaces it.
type EditTaskJSON struct {
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	Done        *string `json:"done,omitempty"`
	How         *string `json:"how,omitempty"`
	// Tags are a draft's new tags (ADR-0115 point 2).
	Profile *string   `json:"profile,omitempty"`
	Tags    *[]string `json:"tags,omitempty"`
}

// CancelTaskJSON is a request to cancel a task.
type CancelTaskJSON struct {
	Reason string `json:"reason,omitempty"`
}
