package local

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeNotices struct {
	out       []NoticeJSON
	err       error
	dismissed []string
}

func (f *fakeNotices) Notices(context.Context) ([]NoticeJSON, error) { return f.out, f.err }

func (f *fakeNotices) DismissNotice(_ context.Context, key string) error {
	if key != "recipe:a.yaml" {
		return fmt.Errorf("notice %q: %w", key, ErrNotFound)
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
	want := []NoticeJSON{{Key: "recipe:a.yaml", Text: "recipe file a.yaml is left out: bad", Since: time.Unix(5, 0).UTC()}}
	f := &fakeNotices{out: want}
	_, ts := newServer(t, &fakeLayer{}, WithNotices(f))
	c := &Client{URL: ts.URL, Token: token}
	ctx := context.Background()

	got, err := c.Notices(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, got)

	require.NoError(t, c.DismissNotice(ctx, "recipe:a.yaml"))
	assert.Equal(t, []string{"recipe:a.yaml"}, f.dismissed)

	err = c.DismissNotice(ctx, "nope")
	assert.ErrorContains(t, err, "404")
	assert.Equal(t, http.StatusBadRequest, do(t, ts, "POST", "/v1/notices/dismiss", `{}`, bearer()).StatusCode)
	assert.Equal(t, http.StatusBadRequest, do(t, ts, "POST", "/v1/notices/dismiss", `not json`, bearer()).StatusCode)
	assert.Len(t, f.dismissed, 1, "none of those dismissed anything")
}

func TestTheNoticesRoutesNeedTheBearerToken(t *testing.T) {
	f := &fakeNotices{out: []NoticeJSON{{Key: "a", Text: "t"}}}
	_, ts := newServer(t, &fakeLayer{}, WithNotices(f))
	for _, auth := range []string{"", "Bearer wrong"} {
		assert.Equal(t, http.StatusUnauthorized, do(t, ts, "GET", "/v1/notices", "", auth).StatusCode, auth)
		assert.Equal(t, http.StatusUnauthorized, do(t, ts, "POST", "/v1/notices/dismiss", `{"key":"recipe:a.yaml"}`, auth).StatusCode, auth)
	}
	assert.Empty(t, f.dismissed)
}

func TestNoNoticesIsAnEmptyListAndAFailingOneAnError(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{}, WithNotices(&fakeNotices{}))
	got, err := (&Client{URL: ts.URL, Token: token}).Notices(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, got, "empty is an array")
	assert.Empty(t, got)

	_, ts = newServer(t, &fakeLayer{}, WithNotices(&fakeNotices{err: errors.New("boom")}))
	_, err = (&Client{URL: ts.URL, Token: token}).Notices(context.Background())
	assert.ErrorContains(t, err, "500")
}
