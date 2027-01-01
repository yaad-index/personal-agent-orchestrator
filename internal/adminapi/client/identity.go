package client

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Subjects lists the human subjects.
func (c *Client) Subjects(ctx context.Context) ([]apitypes.SubjectJSON, error) {
	var out []apitypes.SubjectJSON
	err := c.do(ctx, http.MethodGet, "/v1/identity/subjects", nil, http.StatusOK, &out)
	return out, err
}

// AddSubject creates a human subject.
func (c *Client) AddSubject(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPost, "/v1/identity/subjects", apitypes.SubjectJSON{Name: name}, http.StatusNoContent, nil)
}

// RemoveSubject deletes a subject and its bindings.
func (c *Client) RemoveSubject(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/identity/subjects/"+url.PathEscape(name), nil, http.StatusNoContent, nil)
}

// SignOutSubject ends every sign-in the person has to the user UI (ADR-0162).
func (c *Client) SignOutSubject(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/identity/subjects/"+url.PathEscape(name)+"/sessions", nil, http.StatusNoContent, nil)
}

// SetOperator flags a subject as an operator, or clears the flag.
func (c *Client) SetOperator(ctx context.Context, name string, on bool) error {
	return c.do(ctx, http.MethodPut, "/v1/identity/subjects/"+url.PathEscape(name)+"/operator", apitypes.OperatorRequest{Operator: on}, http.StatusNoContent, nil)
}

// SetChannel updates one route. An empty override follows the base.
func (c *Client) SetChannel(ctx context.Context, name, purpose, channel string) error {
	return c.do(ctx, http.MethodPut, "/v1/identity/subjects/"+url.PathEscape(name)+"/channels/"+url.PathEscape(purpose), apitypes.PermissionRequest{Channel: channel}, http.StatusNoContent, nil)
}

// SetChatLevel sets the least level of pao's notices a subject's chat shows.
func (c *Client) SetChatLevel(ctx context.Context, name, level string) error {
	return c.do(ctx, http.MethodPut, "/v1/identity/subjects/"+url.PathEscape(name)+"/chat-level", apitypes.ChatLevelJSON{Level: level}, http.StatusNoContent, nil)
}

// SetPermission sets a subject's permission channel, or with "" its private
// conversation.
func (c *Client) SetPermission(ctx context.Context, name, channel string) error {
	return c.do(ctx, http.MethodPut, "/v1/identity/subjects/"+url.PathEscape(name)+"/permission", apitypes.PermissionRequest{Channel: channel}, http.StatusNoContent, nil)
}

// SetSubjectSkills sets a subject's own skills source, or with "" removes it.
func (c *Client) SetSubjectSkills(ctx context.Context, name, dir string) error {
	return c.do(ctx, http.MethodPut, "/v1/identity/subjects/"+url.PathEscape(name)+"/skills", apitypes.SkillsSourceJSON{Skills: dir}, http.StatusNoContent, nil)
}

// ChangeSubjectTags changes the tags a subject carries and returns them.
func (c *Client) ChangeSubjectTags(ctx context.Context, name string, change apitypes.TagChangeJSON) ([]string, error) {
	var out apitypes.TagsJSON
	err := c.do(ctx, http.MethodPatch, "/v1/identity/subjects/"+url.PathEscape(name)+"/tags", change, http.StatusOK, &out)
	return out.Tags, err
}

// Bindings lists the bindings, of one subject when subject is not empty.
func (c *Client) Bindings(ctx context.Context, subject string) ([]apitypes.BindingJSON, error) {
	var out []apitypes.BindingJSON
	p := "/v1/identity/bindings"
	if subject != "" {
		p += "?subject=" + url.QueryEscape(subject)
	}
	err := c.do(ctx, http.MethodGet, p, nil, http.StatusOK, &out)
	return out, err
}

// Bind ties a (channel, sender) pair to a subject.
func (c *Client) Bind(ctx context.Context, b apitypes.BindingJSON) error {
	return c.do(ctx, http.MethodPost, "/v1/identity/bindings", b, http.StatusNoContent, nil)
}

// Revoke removes a binding.
func (c *Client) Revoke(ctx context.Context, channel, sender string) error {
	q := url.Values{"channel": {channel}, "sender": {sender}}
	return c.do(ctx, http.MethodDelete, "/v1/identity/bindings?"+q.Encode(), nil, http.StatusNoContent, nil)
}

// Invite issues an invitation for a subject; the answer carries its secret, shown
// only here. ttl 0 means the default.
func (c *Client) Invite(ctx context.Context, subject string, ttl time.Duration) (apitypes.InvitationJSON, error) {
	var out apitypes.InvitationJSON
	err := c.do(ctx, http.MethodPost, "/v1/identity/invitations", apitypes.InviteRequest{Subject: subject, TTLSeconds: int(ttl / time.Second)}, http.StatusCreated, &out)
	return out, err
}

// Invitations lists the outstanding invitations, without their secrets.
func (c *Client) Invitations(ctx context.Context) ([]apitypes.InvitationJSON, error) {
	var out []apitypes.InvitationJSON
	err := c.do(ctx, http.MethodGet, "/v1/identity/invitations", nil, http.StatusOK, &out)
	return out, err
}

// RevokeInvitation removes an outstanding invitation.
func (c *Client) RevokeInvitation(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/identity/invitations/"+url.PathEscape(id), nil, http.StatusNoContent, nil)
}
