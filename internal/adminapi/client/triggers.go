package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// Triggers lists the triggers.
func (c *Client) Triggers(ctx context.Context) ([]trigger.Trigger, error) {
	var out []trigger.Trigger
	err := c.do(ctx, http.MethodGet, "/v1/triggers", nil, http.StatusOK, &out)
	return out, err
}

// Trigger reads one trigger.
func (c *Client) Trigger(ctx context.Context, name string) (trigger.Trigger, error) {
	var out trigger.Trigger
	err := c.do(ctx, http.MethodGet, "/v1/triggers/"+url.PathEscape(name), nil, http.StatusOK, &out)
	return out, err
}

// SetTrigger makes or replaces a trigger, and returns the key a new call
// trigger was given.
func (c *Client) SetTrigger(ctx context.Context, t trigger.Trigger) (apitypes.SetTriggerJSON, error) {
	var out apitypes.SetTriggerJSON
	err := c.do(ctx, http.MethodPut, "/v1/triggers/"+url.PathEscape(t.Name), t, http.StatusOK, &out)
	return out, err
}

// RotateTriggerKey gives a call trigger a new key.
func (c *Client) RotateTriggerKey(ctx context.Context, name string) (string, error) {
	var out apitypes.KeyJSON
	err := c.do(ctx, http.MethodPost, "/v1/triggers/"+url.PathEscape(name)+"/key", nil, http.StatusOK, &out)
	return out.Key, err
}

// RemoveTrigger removes a trigger.
func (c *Client) RemoveTrigger(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/triggers/"+url.PathEscape(name), nil, http.StatusNoContent, nil)
}

// FireTrigger fires a trigger by hand and returns the task it made.
func (c *Client) FireTrigger(ctx context.Context, name string, in trigger.FireInput) (task.Task, error) {
	var out task.Task
	err := c.do(ctx, http.MethodPost, "/v1/triggers/"+url.PathEscape(name)+"/fire", in, http.StatusOK, &out)
	return out, err
}

// ResumeTrigger resumes a paused trigger.
func (c *Client) ResumeTrigger(ctx context.Context, name string) (trigger.Trigger, error) {
	var out trigger.Trigger
	err := c.do(ctx, http.MethodPost, "/v1/triggers/"+url.PathEscape(name)+"/resume", nil, http.StatusOK, &out)
	return out, err
}

// AcceptTrigger accepts a trigger an agent set unseen, as it stands.
func (c *Client) AcceptTrigger(ctx context.Context, name string) (trigger.Trigger, error) {
	var out trigger.Trigger
	err := c.do(ctx, http.MethodPost, "/v1/triggers/"+url.PathEscape(name)+"/accept", nil, http.StatusOK, &out)
	return out, err
}

// UnscheduleTrigger removes a trigger's schedule and nothing else.
func (c *Client) UnscheduleTrigger(ctx context.Context, name string) (trigger.Trigger, error) {
	var out trigger.Trigger
	err := c.do(ctx, http.MethodPost, "/v1/triggers/"+url.PathEscape(name)+"/unschedule", nil, http.StatusOK, &out)
	return out, err
}
