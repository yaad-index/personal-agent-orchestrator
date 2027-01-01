package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// CreateTask creates a task as the operator.
func (c *Client) CreateTask(ctx context.Context, n apitypes.NewTaskJSON) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks", n, http.StatusCreated, &out)
	return out, err
}

// Tasks lists the tasks the operator may see.
func (c *Client) Tasks(ctx context.Context) ([]apitypes.TaskJSON, error) {
	var out []apitypes.TaskJSON
	err := c.do(ctx, http.MethodGet, "/v1/tasks", nil, http.StatusOK, &out)
	return out, err
}

// ResumeTask makes a paused task open again, as the operator.
func (c *Client) ResumeTask(ctx context.Context, id string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/resume", nil, http.StatusOK, &out)
	return out, err
}

// RetryTask puts a failed or canceled task back to open, as the operator.
func (c *Client) RetryTask(ctx context.Context, id string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/retry", nil, http.StatusOK, &out)
	return out, err
}

// DismissTask acknowledges a task needing attention, as the operator.
func (c *Client) DismissTask(ctx context.Context, id string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/dismiss", nil, http.StatusOK, &out)
	return out, err
}

// CancelTask cancels a task as the operator.
func (c *Client) CancelTask(ctx context.Context, id, reason string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/cancel", apitypes.CancelTaskJSON{Reason: reason}, http.StatusOK, &out)
	return out, err
}

// CommentTask comments on a task as the operator.
func (c *Client) CommentTask(ctx context.Context, id, text string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/comment", apitypes.CommentTaskJSON{Comment: text}, http.StatusOK, &out)
	return out, err
}

// SetTaskPriority changes a task's priority as the operator.
func (c *Client) SetTaskPriority(ctx context.Context, id, priority string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPut, "/v1/tasks/"+url.PathEscape(id)+"/priority", apitypes.PriorityTaskJSON{Priority: priority}, http.StatusOK, &out)
	return out, err
}

// EditTask edits a task's text as the operator.
func (c *Client) EditTask(ctx context.Context, id string, e apitypes.EditTaskJSON) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPatch, "/v1/tasks/"+url.PathEscape(id), e, http.StatusOK, &out)
	return out, err
}

// ReleaseTask releases a task from its assignee as the operator.
func (c *Client) ReleaseTask(ctx context.Context, id, reason string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/release", apitypes.CancelTaskJSON{Reason: reason}, http.StatusOK, &out)
	return out, err
}

// AcceptTask accepts a task as it stands, as the operator.
func (c *Client) AcceptTask(ctx context.Context, id string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/accept", nil, http.StatusOK, &out)
	return out, err
}

// RejectTask rejects a task the operator has not accepted, canceling it, as
// the operator.
func (c *Client) RejectTask(ctx context.Context, id, reason string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/reject", apitypes.CancelTaskJSON{Reason: reason}, http.StatusOK, &out)
	return out, err
}

// PromoteTask turns a draft into an open task, as the operator.
func (c *Client) PromoteTask(ctx context.Context, id string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/promote", nil, http.StatusOK, &out)
	return out, err
}

// Task reads one task.
func (c *Client) Task(ctx context.Context, id string) (apitypes.TaskJSON, error) {
	var out apitypes.TaskJSON
	err := c.do(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id), nil, http.StatusOK, &out)
	return out, err
}
