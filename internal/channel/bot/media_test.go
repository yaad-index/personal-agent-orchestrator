package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// fileServer answers getFile and serves the files, as the chat service does:
// the download address carries the bot's credential.
func fileServer(t *testing.T, files map[string]string, status int) *httptest.Server {
	return fileServerWith(t, files, status, false, 0)
}

// fileServerWith is fileServer that may drop the download's connection, or
// say a file is smaller than it is.
func fileServerWith(t *testing.T, files map[string]string, status int, drop bool, claimedSize int) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/bot"+tok+"/getFile":
			_ = r.ParseMultipartForm(1 << 20)
			id := r.FormValue("file_id")
			data, ok := files[id]
			if !ok {
				w.WriteHeader(400)
				_, _ = fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: invalid file_id"}`)
				return
			}
			size := len(data)
			if claimedSize > 0 {
				size = claimedSize
			}
			b, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"file_id": id, "file_unique_id": "u" + id, "file_size": size, "file_path": "docs/" + id}})
			_, _ = w.Write(b)
		case strings.HasPrefix(r.URL.Path, "/file/bot"+tok+"/docs/"):
			if drop {
				conn, _, _ := w.(http.Hijacker).Hijack()
				_ = conn.Close()
				return
			}
			if status != 0 {
				w.WriteHeader(status)
				return
			}
			_, _ = fmt.Fprint(w, files[strings.TrimPrefix(r.URL.Path, "/file/bot"+tok+"/docs/")])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func fetcher(t *testing.T, ts *httptest.Server) *Bot {
	t.Helper()
	b, err := newBot(adapter.Spec{Name: "chat", Kind: "bot", Credential: tok, Channels: []string{"chat"},
		Options: map[string]any{"endpoint": ts.URL + "/bot{token}/{method}", "poll_timeout": 0}}, &handler{})
	require.NoError(t, err)
	return b
}

func TestAFileIsFetchedByItsIDThroughTheBot(t *testing.T) {
	b := fetcher(t, fileServer(t, map[string]string{"f1": "hello file"}, 0))
	var _ adapter.Fetcher = b
	data, err := b.Fetch(context.Background(), "f1", 1<<20)
	require.NoError(t, err)
	assert.Equal(t, "hello file", string(data))
}

func TestAFetchThatFailsNeverNamesTheCredential(t *testing.T) {
	for name, c := range map[string]struct {
		ts  *httptest.Server
		ref string
		max int64
	}{
		"unknown file": {fileServer(t, map[string]string{}, 0), "nope", 1 << 20},
		"download 500": {fileServer(t, map[string]string{"f1": "x"}, 500), "f1", 1 << 20},
		"too large":    {fileServer(t, map[string]string{"f1": strings.Repeat("x", 100)}, 0), "f1", 10},
		"no reference": {fileServer(t, map[string]string{}, 0), "", 1 << 20},
	} {
		_, err := fetcher(t, c.ts).Fetch(context.Background(), c.ref, c.max)
		require.Error(t, err, name)
		assert.NotContains(t, err.Error(), "TOK-SECRET", name)
		assert.NotContains(t, err.Error(), c.ts.URL, name)
	}
}

func TestAnAttachmentIsNamedTypedAndSizedForEachKind(t *testing.T) {
	for _, c := range []struct {
		m    *models.Message
		want core.Attachment
		size int64
	}{
		{&models.Message{Voice: &models.Voice{FileID: "v", FileSize: 9}}, core.Attachment{Name: "voice.ogg", MIME: "audio/ogg", Ref: "v"}, 9},
		{&models.Message{Audio: &models.Audio{FileID: "a", FileName: "song.mp3", MimeType: "audio/mpeg"}}, core.Attachment{Name: "song.mp3", MIME: "audio/mpeg", Ref: "a"}, 0},
		{&models.Message{Photo: []models.PhotoSize{{FileID: "small", FileSize: 1}, {FileID: "big", FileSize: 50}}}, core.Attachment{Name: "photo.jpg", MIME: "image/jpeg", Ref: "big"}, 50},
		{&models.Message{Video: &models.Video{FileID: "vid"}}, core.Attachment{Name: "video.mp4", MIME: "video/mp4", Ref: "vid"}, 0},
		{&models.Message{VideoNote: &models.VideoNote{FileID: "vn", FileSize: 3}}, core.Attachment{Name: "video-note.mp4", MIME: "video/mp4", Ref: "vn"}, 3},
		{&models.Message{Animation: &models.Animation{FileID: "gif", FileName: "a.gif", MimeType: "image/gif"}}, core.Attachment{Name: "a.gif", MIME: "image/gif", Ref: "gif"}, 0},
		{&models.Message{Document: &models.Document{FileID: "d", FileName: "report.pdf", MimeType: "application/pdf", FileSize: 7}}, core.Attachment{Name: "report.pdf", MIME: "application/pdf", Ref: "d"}, 7},
		{&models.Message{Document: &models.Document{FileID: "d2"}}, core.Attachment{Name: "file", MIME: "application/octet-stream", Ref: "d2"}, 0},
	} {
		got, size := attachmentOf(c.m)
		require.NotNil(t, got, c.want.Ref)
		assert.Equal(t, c.want, *got, c.want.Ref)
		assert.Equal(t, c.size, size, c.want.Ref)
	}
	for _, m := range []*models.Message{{Sticker: &models.Sticker{}}, {Location: &models.Location{}}, {Text: "hi"}} {
		got, _ := attachmentOf(m)
		assert.Nil(t, got, "nothing to fetch")
	}
}

// TestAFetchThatBreaksInTransitNeverNamesTheCredential covers the failures
// whose errors would carry the request's address, and with it the credential.
func TestAFetchThatBreaksInTransitNeverNamesTheCredential(t *testing.T) {
	dead := fileServer(t, map[string]string{"f1": "x"}, 0)
	b := fetcher(t, dead)
	dead.Close()
	_, err := b.Fetch(context.Background(), "f1", 1<<20)
	require.Error(t, err, "the service is gone")
	assert.NotContains(t, err.Error(), "TOK-SECRET")

	dropped := fileServerWith(t, map[string]string{"f1": "x"}, 0, true, 0)
	_, err = fetcher(t, dropped).Fetch(context.Background(), "f1", 1<<20)
	require.Error(t, err, "the download's connection drops")
	assert.NotContains(t, err.Error(), "TOK-SECRET")
	assert.NotContains(t, err.Error(), "/file/bot")
}

func TestAFileLargerThanTheServiceSaidIsStillCut(t *testing.T) {
	ts := fileServerWith(t, map[string]string{"f1": strings.Repeat("x", 100)}, 0, false, 5)
	_, err := fetcher(t, ts).Fetch(context.Background(), "f1", 10)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "more than")
}
