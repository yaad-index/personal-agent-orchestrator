package speech

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// endpoint answers as an OpenAI-compatible transcription endpoint, and keeps
// the last request it was sent.
type endpoint struct {
	status int
	answer string
	got    struct {
		path, auth, file, name, model, language string
	}
}

func (e *endpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.got.path, e.got.auth = r.URL.Path, r.Header.Get("Authorization")
	if err := r.ParseMultipartForm(1 << 20); err == nil {
		e.got.model, e.got.language = r.FormValue("model"), r.FormValue("language")
		if f, h, err := r.FormFile("file"); err == nil {
			b, _ := io.ReadAll(f)
			e.got.file, e.got.name = string(b), h.Filename
		}
	}
	if e.status != 0 {
		w.WriteHeader(e.status)
	}
	_, _ = io.WriteString(w, e.answer)
}

func serve(t *testing.T, e *endpoint) string {
	t.Helper()
	ts := httptest.NewServer(e)
	t.Cleanup(ts.Close)
	return ts.URL + "/v1"
}

func TestARecordingIsPostedAndItsTextReturned(t *testing.T) {
	e := &endpoint{answer: `{"text":"  turn the lights off  ","language":"en"}`}
	c := Client{URL: serve(t, e), Language: "de"}
	text, err := c.Transcribe(context.Background(), "voice.ogg", []byte("OGGDATA"))
	require.NoError(t, err)
	assert.Equal(t, "turn the lights off", text)
	assert.Equal(t, "/v1/audio/transcriptions", e.got.path)
	assert.Equal(t, "OGGDATA", e.got.file)
	assert.Equal(t, "voice.ogg", e.got.name)
	assert.Equal(t, "whisper-1", e.got.model)
	assert.Equal(t, "de", e.got.language)
	assert.Empty(t, e.got.auth, "no credential where none is configured")
}

func TestNoLanguageLeavesItToTheEndpoint(t *testing.T) {
	e := &endpoint{answer: `{"text":""}`}
	text, err := Client{URL: serve(t, e)}.Transcribe(context.Background(), "v.ogg", []byte("x"))
	require.NoError(t, err)
	assert.Empty(t, text, "nothing said is an empty text, not an error")
	assert.Empty(t, e.got.language)
}

func TestTheTokenIsSentAsABearerAndNeverEchoed(t *testing.T) {
	e := &endpoint{status: 401, answer: "bad token stt-SECRET"}
	c := Client{URL: serve(t, e), Token: func() (string, error) { return "stt-SECRET", nil }}
	_, err := c.Transcribe(context.Background(), "v.ogg", []byte("x"))
	require.Error(t, err)
	assert.Equal(t, "Bearer stt-SECRET", e.got.auth)
	assert.Contains(t, err.Error(), "answered 401")
	assert.NotContains(t, err.Error(), "stt-SECRET")

	c.Token = func() (string, error) { return "", errors.New("secret file missing") }
	_, err = c.Transcribe(context.Background(), "v.ogg", []byte("x"))
	assert.ErrorContains(t, err, "credential: secret file missing")
}

func TestAnAnswerWithoutTextOrAnUnreachableEndpointIsAnError(t *testing.T) {
	for name, answer := range map[string]string{"not json": "<html>", "no text": `{"language":"en"}`} {
		_, err := Client{URL: serve(t, &endpoint{answer: answer})}.Transcribe(context.Background(), "v.ogg", []byte("x"))
		assert.ErrorContains(t, err, "has no text", name)
	}
	ts := httptest.NewServer(http.NotFoundHandler())
	url := ts.URL
	ts.Close()
	_, err := Client{URL: url}.Transcribe(context.Background(), "v.ogg", []byte("x"))
	assert.EqualError(t, err, "the transcription endpoint could not be reached")
}
