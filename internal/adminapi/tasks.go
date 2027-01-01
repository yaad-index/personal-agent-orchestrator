package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// TasksAPI is the operator's task operations, under the same checks as every
// other surface's.
type TasksAPI interface {
	Create(ctx context.Context, who access.Subject, n apitypes.NewTaskJSON) (apitypes.TaskJSON, error)
	List(ctx context.Context, who access.Subject) ([]apitypes.TaskJSON, error)
	Get(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error)
	Cancel(ctx context.Context, who access.Subject, id, reason string) (apitypes.TaskJSON, error)
	// Resume makes a paused task open again, once its owner holds its tags.
	Resume(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error)
	// Retry puts a failed or canceled task back to open to be dispatched again.
	Retry(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error)
	// Dismiss acknowledges a task needing attention, so it no longer needs attention.
	Dismiss(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error)
	// Comment adds the operator's comment to a task and delivers it to its
	// assignee (ADR-0072 point 2).
	Comment(ctx context.Context, who access.Subject, id, text string) (apitypes.TaskJSON, error)
	// Edit changes a task's text (ADR-0072 point 3).
	Edit(ctx context.Context, who access.Subject, id string, e apitypes.EditTaskJSON) (apitypes.TaskJSON, error)
	// Release takes a task back from its assignee (ADR-0072 point 4).
	Release(ctx context.Context, who access.Subject, id, reason string) (apitypes.TaskJSON, error)
	// Accept accepts a task as it stands, turning its standing authorization
	// back on (ADR-0072 point 6).
	Accept(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error)
	// Reject rejects a task the operator has not accepted, canceling it
	// (ADR-0073 points 5 and 6).
	Reject(ctx context.Context, who access.Subject, id, reason string) (apitypes.TaskJSON, error)
	// SetPriority changes a task's priority (ADR-0113 point 5).
	SetPriority(ctx context.Context, who access.Subject, id, priority string) (apitypes.TaskJSON, error)
	// Promote turns a draft into an open task (ADR-0115 point 3).
	Promote(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error)
}

// WithTasks serves the task routes.
func WithTasks(a TasksAPI) Option { return func(s *Server) { s.tasks = a } }

func (s *Server) registerTasks(mux routeRegistrar) {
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
	s.taskReply(w)(s.tasks.Promote(r.Context(), access.Operator, r.PathValue("id")))
}

func (s *Server) commentTask(w http.ResponseWriter, r *http.Request) {
	var req apitypes.CommentTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a comment is a JSON object")
		return
	}
	s.taskReply(w)(s.tasks.Comment(r.Context(), access.Operator, r.PathValue("id"), req.Comment))
}

func (s *Server) priorityTask(w http.ResponseWriter, r *http.Request) {
	var req apitypes.PriorityTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req); err != nil || req.Priority == "" {
		writeError(w, http.StatusBadRequest, "a priority change is a JSON object naming the priority")
		return
	}
	s.taskReply(w)(s.tasks.SetPriority(r.Context(), access.Operator, r.PathValue("id"), req.Priority))
}

func (s *Server) editTask(w http.ResponseWriter, r *http.Request) {
	var req apitypes.EditTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "an edit is a JSON object")
		return
	}
	s.taskReply(w)(s.tasks.Edit(r.Context(), access.Operator, r.PathValue("id"), req))
}

func (s *Server) releaseTask(w http.ResponseWriter, r *http.Request) {
	var req apitypes.CancelTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a release request is a JSON object")
		return
	}
	s.taskReply(w)(s.tasks.Release(r.Context(), access.Operator, r.PathValue("id"), req.Reason))
}

func (s *Server) acceptTask(w http.ResponseWriter, r *http.Request) {
	s.taskReply(w)(s.tasks.Accept(r.Context(), access.Operator, r.PathValue("id")))
}

func (s *Server) rejectTask(w http.ResponseWriter, r *http.Request) {
	var req apitypes.CancelTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a reject request is a JSON object")
		return
	}
	s.taskReply(w)(s.tasks.Reject(r.Context(), access.Operator, r.PathValue("id"), req.Reason))
}

// taskReply writes a task, or the error that stopped the act on it.
func (s *Server) taskReply(w http.ResponseWriter) func(apitypes.TaskJSON, error) {
	return func(t apitypes.TaskJSON, err error) {
		if err != nil {
			writeError(w, taskStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}
}

func (s *Server) resumeTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.tasks.Resume(r.Context(), access.Operator, r.PathValue("id"))
	if err != nil {
		writeError(w, taskStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) retryTask(w http.ResponseWriter, r *http.Request) {
	s.taskReply(w)(s.tasks.Retry(r.Context(), access.Operator, r.PathValue("id")))
}

func (s *Server) dismissTask(w http.ResponseWriter, r *http.Request) {
	s.taskReply(w)(s.tasks.Dismiss(r.Context(), access.Operator, r.PathValue("id")))
}

func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	var req apitypes.CancelTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a cancel request is a JSON object")
		return
	}
	t, err := s.tasks.Cancel(r.Context(), access.Operator, r.PathValue("id"), req.Reason)
	if err != nil {
		writeError(w, taskStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func taskStatus(err error) int {
	switch {
	case errors.Is(err, task.ErrNotFound), errors.Is(err, apitypes.ErrNotFound):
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
	var req apitypes.NewTaskJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a task request is a JSON object")
		return
	}
	t, err := s.tasks.Create(r.Context(), access.Operator, req)
	if err != nil {
		writeError(w, taskStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	out, err := s.tasks.List(r.Context(), access.Operator)
	if err != nil && len(out) == 0 {
		writeError(w, taskStatus(err), err.Error())
		return
	}
	if out == nil {
		out = []apitypes.TaskJSON{}
	}
	// Tasks that read are listed even when some file did not: the operator is
	// told of those in the header, to mend them.
	if err != nil {
		w.Header().Set("Pao-Warning", url.QueryEscape(err.Error()))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.tasks.Get(r.Context(), access.Operator, r.PathValue("id"))
	if err != nil {
		writeError(w, taskStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, t)
}
