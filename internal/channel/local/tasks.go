package local

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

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

// TasksAPI is the operator's task operations, under the same checks as every
// other surface's.
type TasksAPI interface {
	Create(ctx context.Context, n NewTaskJSON) (TaskJSON, error)
	List(ctx context.Context) ([]TaskJSON, error)
	Get(ctx context.Context, id string) (TaskJSON, error)
	Cancel(ctx context.Context, id, reason string) (TaskJSON, error)
	// Resume makes a paused task open again, once its owner holds its tags.
	Resume(ctx context.Context, id string) (TaskJSON, error)
	// Retry puts a failed or canceled task back to open to be dispatched again.
	Retry(ctx context.Context, id string) (TaskJSON, error)
	// Dismiss acknowledges a task needing attention, so it no longer needs attention.
	Dismiss(ctx context.Context, id string) (TaskJSON, error)
	// Comment adds the operator's comment to a task and delivers it to its
	// assignee (ADR-0072 point 2).
	Comment(ctx context.Context, id, text string) (TaskJSON, error)
	// Edit changes a task's text (ADR-0072 point 3).
	Edit(ctx context.Context, id string, e EditTaskJSON) (TaskJSON, error)
	// Release takes a task back from its assignee (ADR-0072 point 4).
	Release(ctx context.Context, id, reason string) (TaskJSON, error)
	// Accept accepts a task as it stands, turning its standing authorization
	// back on (ADR-0072 point 6).
	Accept(ctx context.Context, id string) (TaskJSON, error)
	// Reject rejects a task the operator has not accepted, canceling it
	// (ADR-0073 points 5 and 6).
	Reject(ctx context.Context, id, reason string) (TaskJSON, error)
	// SetPriority changes a task's priority (ADR-0113 point 5).
	SetPriority(ctx context.Context, id, priority string) (TaskJSON, error)
	// Promote turns a draft into an open task (ADR-0115 point 3).
	Promote(ctx context.Context, id string) (TaskJSON, error)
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

// WithTasks serves the task routes.
func WithTasks(a TasksAPI) Option { return func(s *Server) { s.tasks = a } }

func (s *Server) registerTasks(mux *http.ServeMux) {
	if s.tasks == nil {
		return
	}
	mux.HandleFunc("POST /v1/tasks", s.auth(s.createTask))
	mux.HandleFunc("GET /v1/tasks", s.auth(s.listTasks))
	mux.HandleFunc("GET /v1/tasks/{id}", s.auth(s.getTask))
	mux.HandleFunc("POST /v1/tasks/{id}/cancel", s.auth(s.cancelTask))
	mux.HandleFunc("POST /v1/tasks/{id}/resume", s.auth(s.resumeTask))
	mux.HandleFunc("POST /v1/tasks/{id}/retry", s.auth(s.retryTask))
	mux.HandleFunc("POST /v1/tasks/{id}/dismiss", s.auth(s.dismissTask))
	mux.HandleFunc("POST /v1/tasks/{id}/comment", s.auth(s.commentTask))
	mux.HandleFunc("PATCH /v1/tasks/{id}", s.auth(s.editTask))
	mux.HandleFunc("POST /v1/tasks/{id}/release", s.auth(s.releaseTask))
	mux.HandleFunc("POST /v1/tasks/{id}/accept", s.auth(s.acceptTask))
	mux.HandleFunc("POST /v1/tasks/{id}/reject", s.auth(s.rejectTask))
	mux.HandleFunc("PUT /v1/tasks/{id}/priority", s.auth(s.priorityTask))
	mux.HandleFunc("POST /v1/tasks/{id}/promote", s.auth(s.promoteTask))
}

func (s *Server) promoteTask(w http.ResponseWriter, r *http.Request) {
	s.taskReply(w)(s.tasks.Promote(r.Context(), r.PathValue("id")))
}

func (s *Server) commentTask(w http.ResponseWriter, r *http.Request) {
	var req CommentTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a comment is a JSON object")
		return
	}
	s.taskReply(w)(s.tasks.Comment(r.Context(), r.PathValue("id"), req.Comment))
}

func (s *Server) priorityTask(w http.ResponseWriter, r *http.Request) {
	var req PriorityTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req); err != nil || req.Priority == "" {
		writeError(w, http.StatusBadRequest, "a priority change is a JSON object naming the priority")
		return
	}
	s.taskReply(w)(s.tasks.SetPriority(r.Context(), r.PathValue("id"), req.Priority))
}

func (s *Server) editTask(w http.ResponseWriter, r *http.Request) {
	var req EditTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "an edit is a JSON object")
		return
	}
	s.taskReply(w)(s.tasks.Edit(r.Context(), r.PathValue("id"), req))
}

func (s *Server) releaseTask(w http.ResponseWriter, r *http.Request) {
	var req CancelTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a release request is a JSON object")
		return
	}
	s.taskReply(w)(s.tasks.Release(r.Context(), r.PathValue("id"), req.Reason))
}

func (s *Server) acceptTask(w http.ResponseWriter, r *http.Request) {
	s.taskReply(w)(s.tasks.Accept(r.Context(), r.PathValue("id")))
}

func (s *Server) rejectTask(w http.ResponseWriter, r *http.Request) {
	var req CancelTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a reject request is a JSON object")
		return
	}
	s.taskReply(w)(s.tasks.Reject(r.Context(), r.PathValue("id"), req.Reason))
}

// taskReply writes a task, or the error that stopped the act on it.
func (s *Server) taskReply(w http.ResponseWriter) func(TaskJSON, error) {
	return func(t TaskJSON, err error) {
		if err != nil {
			writeError(w, taskStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}
}

func (s *Server) resumeTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.tasks.Resume(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, taskStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) retryTask(w http.ResponseWriter, r *http.Request) {
	s.taskReply(w)(s.tasks.Retry(r.Context(), r.PathValue("id")))
}

func (s *Server) dismissTask(w http.ResponseWriter, r *http.Request) {
	s.taskReply(w)(s.tasks.Dismiss(r.Context(), r.PathValue("id")))
}

// CancelTaskJSON is a request to cancel a task.
type CancelTaskJSON struct {
	Reason string `json:"reason,omitempty"`
}

func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	var req CancelTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a cancel request is a JSON object")
		return
	}
	t, err := s.tasks.Cancel(r.Context(), r.PathValue("id"), req.Reason)
	if err != nil {
		writeError(w, taskStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func taskStatus(err error) int {
	switch {
	case errors.Is(err, task.ErrNotFound), errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, task.ErrBadRequest):
		return http.StatusBadRequest
	case errors.Is(err, task.ErrDenied):
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var req NewTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a task request is a JSON object")
		return
	}
	t, err := s.tasks.Create(r.Context(), req)
	if err != nil {
		writeError(w, taskStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	out, err := s.tasks.List(r.Context())
	if err != nil && len(out) == 0 {
		writeError(w, taskStatus(err), err.Error())
		return
	}
	if out == nil {
		out = []TaskJSON{}
	}
	// Tasks that read are listed even when some file did not: the operator is
	// told of those in the header, to mend them.
	if err != nil {
		w.Header().Set("Pao-Warning", url.QueryEscape(err.Error()))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.tasks.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, taskStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// CreateTask creates a task as the operator.
func (c *Client) CreateTask(ctx context.Context, n NewTaskJSON) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks", n, http.StatusCreated, &out)
	return out, err
}

// Tasks lists the tasks the operator may see.
func (c *Client) Tasks(ctx context.Context) ([]TaskJSON, error) {
	var out []TaskJSON
	err := c.do(ctx, http.MethodGet, "/v1/tasks", nil, http.StatusOK, &out)
	return out, err
}

// ResumeTask makes a paused task open again, as the operator.
func (c *Client) ResumeTask(ctx context.Context, id string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/resume", nil, http.StatusOK, &out)
	return out, err
}

// RetryTask puts a failed or canceled task back to open, as the operator.
func (c *Client) RetryTask(ctx context.Context, id string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/retry", nil, http.StatusOK, &out)
	return out, err
}

// DismissTask acknowledges a task needing attention, as the operator.
func (c *Client) DismissTask(ctx context.Context, id string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/dismiss", nil, http.StatusOK, &out)
	return out, err
}

// CancelTask cancels a task as the operator.
func (c *Client) CancelTask(ctx context.Context, id, reason string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/cancel", CancelTaskJSON{Reason: reason}, http.StatusOK, &out)
	return out, err
}

// CommentTask comments on a task as the operator.
func (c *Client) CommentTask(ctx context.Context, id, text string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/comment", CommentTaskJSON{Comment: text}, http.StatusOK, &out)
	return out, err
}

// SetTaskPriority changes a task's priority as the operator.
func (c *Client) SetTaskPriority(ctx context.Context, id, priority string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPut, "/v1/tasks/"+url.PathEscape(id)+"/priority", PriorityTaskJSON{Priority: priority}, http.StatusOK, &out)
	return out, err
}

// EditTask edits a task's text as the operator.
func (c *Client) EditTask(ctx context.Context, id string, e EditTaskJSON) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPatch, "/v1/tasks/"+url.PathEscape(id), e, http.StatusOK, &out)
	return out, err
}

// ReleaseTask releases a task from its assignee as the operator.
func (c *Client) ReleaseTask(ctx context.Context, id, reason string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/release", CancelTaskJSON{Reason: reason}, http.StatusOK, &out)
	return out, err
}

// AcceptTask accepts a task as it stands, as the operator.
func (c *Client) AcceptTask(ctx context.Context, id string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/accept", nil, http.StatusOK, &out)
	return out, err
}

// RejectTask rejects a task the operator has not accepted, canceling it, as
// the operator.
func (c *Client) RejectTask(ctx context.Context, id, reason string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/reject", CancelTaskJSON{Reason: reason}, http.StatusOK, &out)
	return out, err
}

// PromoteTask turns a draft into an open task, as the operator.
func (c *Client) PromoteTask(ctx context.Context, id string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/promote", nil, http.StatusOK, &out)
	return out, err
}

// Task reads one task.
func (c *Client) Task(ctx context.Context, id string) (TaskJSON, error) {
	var out TaskJSON
	err := c.do(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id), nil, http.StatusOK, &out)
	return out, err
}
