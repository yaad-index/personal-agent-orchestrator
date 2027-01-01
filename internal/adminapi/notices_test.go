package adminapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

type fakeNotices struct {
	out       []apitypes.NoticeJSON
	err       error
	dismissed []string
}

func (f *fakeNotices) Notices(context.Context) ([]apitypes.NoticeJSON, error) { return f.out, f.err }

func (f *fakeNotices) DismissNotice(_ context.Context, key string, rev uint64) error {
	if key != "profile:a.yaml" {
		return fmt.Errorf("notice %q: %w", key, apitypes.ErrNotFound)
	}
	if rev != 3 {
		return fmt.Errorf("notice %q: %w", key, apitypes.ErrNoticeChanged)
	}
	f.dismissed = append(f.dismissed, key)
	return nil
}

func TestTheNoticesRoutesAreAbsentWithoutAnAPI(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{})
	assert.Equal(t, http.StatusNotFound, do(t, ts, "GET", "/v1/notices", "", bearer()).StatusCode)
	assert.Equal(t, http.StatusNotFound, do(t, ts, "POST", "/v1/notices/dismiss", `{"key":"a"}`, bearer()).StatusCode)
}

func TestTheOperatorListsAndDismissesNotices(t *testing.T) {
	want := []apitypes.NoticeJSON{{Key: "profile:a.yaml", Text: "profile file a.yaml is left out: bad", Since: time.Unix(5, 0).UTC(), Rev: 3}}
	f := &fakeNotices{out: want}
	_, ts := newServer(t, &fakeLayer{}, WithNotices(f))
	c := &client.Client{URL: ts.URL, Token: token}
	ctx := context.Background()

	got, err := c.Notices(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, got)

	assert.ErrorContains(t, c.DismissNotice(ctx, "profile:a.yaml", 2), "409", "a revision that is not the one shown dismisses nothing")
	require.NoError(t, c.DismissNotice(ctx, "profile:a.yaml", 3))
	assert.Equal(t, []string{"profile:a.yaml"}, f.dismissed)

	err = c.DismissNotice(ctx, "nope", 1)
	assert.ErrorContains(t, err, "404")
	assert.Equal(t, http.StatusBadRequest, do(t, ts, "POST", "/v1/notices/dismiss", `{}`, bearer()).StatusCode)
	assert.Equal(t, http.StatusBadRequest, do(t, ts, "POST", "/v1/notices/dismiss", `{"key":"profile:a.yaml"}`, bearer()).StatusCode, "a dismissal names the revision shown")
	assert.Equal(t, http.StatusBadRequest, do(t, ts, "POST", "/v1/notices/dismiss", `not json`, bearer()).StatusCode)
	assert.Len(t, f.dismissed, 1, "none of those dismissed anything")
}

func TestTheNoticesRoutesNeedTheBearerToken(t *testing.T) {
	f := &fakeNotices{out: []apitypes.NoticeJSON{{Key: "a", Text: "t"}}}
	_, ts := newServer(t, &fakeLayer{}, WithNotices(f))
	for _, auth := range []string{"", "Bearer wrong"} {
		assert.Equal(t, http.StatusUnauthorized, do(t, ts, "GET", "/v1/notices", "", auth).StatusCode, auth)
		assert.Equal(t, http.StatusUnauthorized, do(t, ts, "POST", "/v1/notices/dismiss", `{"key":"profile:a.yaml"}`, auth).StatusCode, auth)
	}
	assert.Empty(t, f.dismissed)
}

func TestNoNoticesIsAnEmptyListAndAFailingOneAnError(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{}, WithNotices(&fakeNotices{}))
	got, err := (&client.Client{URL: ts.URL, Token: token}).Notices(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, got, "empty is an array")
	assert.Empty(t, got)

	_, ts = newServer(t, &fakeLayer{}, WithNotices(&fakeNotices{err: errors.New("boom")}))
	_, err = (&client.Client{URL: ts.URL, Token: token}).Notices(context.Background())
	assert.ErrorContains(t, err, "500")
}
