package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/upload"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// fetchAdapter is an adapter that fetches from a map of references.
type fetchAdapter struct {
	files map[string]string
	err   error
	asked []string
	max   int64 // the most the last fetch was told to read
}

// limitedAdapter is a fetchAdapter whose service hands a bot files only up to
// limit bytes.
type limitedAdapter struct {
	*fetchAdapter
	limit int64
}

func (l limitedAdapter) FetchLimit() int64 { return l.limit }

func (f *fetchAdapter) Run(context.Context) error { return nil }
func (f *fetchAdapter) Channels() []comm.Channel  { return nil }
func (f *fetchAdapter) Fetch(_ context.Context, ref string, max int64) ([]byte, error) {
	f.asked, f.max = append(f.asked, ref), max
	if f.err != nil {
		return nil, f.err
	}
	return []byte(f.files[ref]), nil
}

func inboxSetup(t *testing.T) (*inbox, *fetchAdapter, string) {
	t.Helper()
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a"}, registry.TempInfo{}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "tmp-x"}, registry.TempInfo{Created: time.Now()}))
	f := &fetchAdapter{files: map[string]string{"f1": "PNGDATA"}}
	state := t.TempDir()
	b := newInbox(state, map[string]adapter.Adapter{"tg": f}, reg, config.DefaultInboxMaxMB<<20)
	b.now = func() time.Time { return time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC) }
	return b, f, state
}

func mediaIn(kind, name string) comm.MediaInbound {
	return comm.MediaInbound{Channel: "chat", Provider: "tg", Agent: "a", Kind: kind,
		Attachment: core.Attachment{Name: name, MIME: "image/jpeg", Ref: "f1"}, Size: 7, Caption: "look"}
}

func TestAPhotoIsKeptInItsAgentsInboxForItAlone(t *testing.T) {
	b, f, state := inboxSetup(t)
	got, err := b.Take(context.Background(), mediaIn("photo", "photo.jpg"))
	require.NoError(t, err)
	assert.Equal(t, []string{"f1"}, f.asked)
	path := got.Attachment.Ref
	assert.True(t, strings.HasPrefix(path, filepath.Join(state, "inbox", "a")+string(filepath.Separator)), path)
	assert.Regexp(t, `/20261129T180000Z-[0-9a-f]{8}-photo\.jpg$`, path)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "PNGDATA", string(data))
	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm(), "pao's own user alone")
	di, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), di.Mode().Perm())
	assert.Equal(t, "[photo: "+path+"]\nlook", got.Text)
	assert.Equal(t, core.Attachment{Name: "photo.jpg", MIME: "image/jpeg", Ref: path}, got.Attachment)

	again, err := b.Take(context.Background(), mediaIn("photo", "photo.jpg"))
	require.NoError(t, err)
	assert.NotEqual(t, path, again.Attachment.Ref, "a second one never overwrites the first")
}

func TestAFileIsDescribedWithItsNameTypeAndSize(t *testing.T) {
	b, _, _ := inboxSetup(t)
	in := mediaIn("file", "report.pdf")
	in.Attachment.MIME, in.Caption = "application/pdf", ""
	got, err := b.Take(context.Background(), in)
	require.NoError(t, err)
	assert.Equal(t, "[file report.pdf (application/pdf, 7 bytes): "+got.Attachment.Ref+"]", got.Text, "no caption, no second line")
}

func TestASentNameIsMadeSafeToKeep(t *testing.T) {
	for name, want := range map[string]string{
		"../../etc/passwd":               "passwd",
		"a b?c*.pdf":                     "a_b_c_.pdf",
		".hidden":                        "hidden",
		"":                               "file",
		"..":                             "file",
		strings.Repeat("x", 90) + ".txt": strings.Repeat("x", 76) + ".txt",
	} {
		assert.Equal(t, want, upload.KeptName(name), name)
	}
}

func TestMediaIsRefusedWhereItCannotBeTakenAndNothingIsFetched(t *testing.T) {
	b, f, state := inboxSetup(t)
	for name, c := range map[string]struct {
		in   comm.MediaInbound
		want string
	}{
		"voice waits for transcription": {mediaIn("voice note", "v.ogg"), comm.ErrNoPreprocessor.Error()},
		"audio waits for transcription": {mediaIn("audio file", "a.mp3"), comm.ErrNoPreprocessor.Error()},
		"a provider that cannot fetch":  {func() comm.MediaInbound { m := mediaIn("photo", "p.jpg"); m.Provider = "other"; return m }(), comm.ErrNoPreprocessor.Error()},
		"an unknown agent":              {func() comm.MediaInbound { m := mediaIn("photo", "p.jpg"); m.Agent = "ghost"; return m }(), `agent "ghost" is not on this node`},
		"too large":                     {func() comm.MediaInbound { m := mediaIn("photo", "p.jpg"); m.Size = 20<<20 + 1; return m }(), "it is 20.1 MB, more than the 20 MB this node takes"},
	} {
		_, err := b.Take(context.Background(), c.in)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
	assert.Empty(t, f.asked, "nothing was fetched")
	_, err := os.Stat(filepath.Join(state, "inbox"))
	assert.True(t, os.IsNotExist(err), "and nothing kept")
}

func TestTheLargestFileTakenIsTheNodesOrItsChannelsIfLower(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a"}, registry.TempInfo{}))
	open, limited := &fetchAdapter{files: map[string]string{"f1": "DATA"}}, &fetchAdapter{files: map[string]string{"f1": "DATA"}}
	b := newInbox(t.TempDir(), map[string]adapter.Adapter{
		"dc": open,
		"tg": limitedAdapter{fetchAdapter: limited, limit: 20 << 20},
	}, reg, 50<<20)

	in := mediaIn("file", "rules.pdf")
	in.Provider, in.Size = "dc", 30<<20
	_, err := b.Take(context.Background(), in)
	require.NoError(t, err, "past the old 20 MB, within the node's 50")
	assert.Equal(t, int64(50<<20), open.max, "read up to the node's own cap")

	in.Size = 50<<20 + 1
	_, err = b.Take(context.Background(), in)
	require.EqualError(t, err, "it is 50.1 MB, more than the 50 MB this node takes")

	in.Provider, in.Size = "tg", 30<<20
	_, err = b.Take(context.Background(), in)
	require.EqualError(t, err, "it is 30.0 MB, more than the 20 MB the channel hands a bot")
	assert.Empty(t, limited.asked, "refused before it is fetched")

	in.Size = 0 // a size the service did not give
	_, err = b.Take(context.Background(), in)
	require.NoError(t, err)
	assert.Equal(t, int64(20<<20), limited.max, "read no further than the channel hands over")

	small := newInbox(t.TempDir(), map[string]adapter.Adapter{"tg": limitedAdapter{fetchAdapter: limited, limit: 20 << 20}}, reg, 5<<20)
	in.Size = 6 << 20
	_, err = small.Take(context.Background(), in)
	require.EqualError(t, err, "it is 6.0 MB, more than the 5 MB this node takes", "the node's own cap where it is the lower")
}

func TestTheNodesCapIsItsInboxMaxMB(t *testing.T) {
	assert.Equal(t, int64(100<<20), inboxMax(config.Orchestrator{InboxMaxMB: 100}))
	assert.Equal(t, int64(20<<20), inboxMax(config.Orchestrator{}), "unset, the default")
}

func TestATemporaryAgentTakesMediaAsAConfiguredOneDoes(t *testing.T) {
	// Temporary or configured is when an agent ends, not what it may be sent
	// (ADR-0080).
	b, f, state := inboxSetup(t)
	m := mediaIn("photo", "photo.jpg")
	m.Agent = "tmp-x"
	got, err := b.Take(context.Background(), m)
	require.NoError(t, err)
	assert.Equal(t, []string{"f1"}, f.asked)
	assert.Equal(t, filepath.Join(state, "inbox", "tmp-x"), filepath.Dir(got.Attachment.Ref), "in its own inbox, as a configured agent's is")
	data, err := os.ReadFile(got.Attachment.Ref)
	require.NoError(t, err)
	assert.Equal(t, "PNGDATA", string(data))
	assert.Equal(t, "[photo: "+got.Attachment.Ref+"]\nlook", got.Text)
}

func TestAFailedFetchKeepsNothing(t *testing.T) {
	b, f, state := inboxSetup(t)
	f.err = errors.New("the download failed")
	_, err := b.Take(context.Background(), mediaIn("photo", "p.jpg"))
	assert.EqualError(t, err, "the download failed")
	entries, _ := os.ReadDir(filepath.Join(state, "inbox", "a"))
	assert.Empty(t, entries)
}

// fakeSpeech transcribes as told, and records what it was sent.
type fakeSpeech struct {
	said string
	err  error
	got  []string
}

func (f *fakeSpeech) Transcribe(_ context.Context, name string, data []byte) (string, error) {
	f.got = append(f.got, name+":"+string(data))
	return f.said, f.err
}

func TestAVoiceNoteIsTranscribedAndItsRecordingKept(t *testing.T) {
	b, _, _ := inboxSetup(t)
	sp := &fakeSpeech{said: "turn off the lights"}
	b.speech, b.maxSeconds = sp, 60
	in := mediaIn("voice note", "voice.ogg")
	in.Seconds = 7
	got, err := b.Take(context.Background(), in)
	require.NoError(t, err)
	assert.Empty(t, got.Echo)
	assert.Equal(t, []string{"voice.ogg:PNGDATA"}, sp.got, "the recording went to the endpoint")
	assert.Equal(t, "[voice note, transcribed]: turn off the lights\n(recording: "+got.Attachment.Ref+")\nlook", got.Text)
	data, err := os.ReadFile(got.Attachment.Ref)
	require.NoError(t, err)
	assert.Equal(t, "PNGDATA", string(data), "kept for the agent to open")

	sp.said = ""
	b.echo = true
	got, err = b.Take(context.Background(), in)
	require.NoError(t, err)
	assert.Equal(t, "(nothing could be made out)", got.Echo)
	in = mediaIn("audio file", "song.mp3")
	in.Caption = ""
	got, err = b.Take(context.Background(), in)
	require.NoError(t, err)
	assert.Equal(t, "[audio file song.mp3, transcribed]: (nothing could be made out)\n(recording: "+got.Attachment.Ref+")", got.Text)
}

func TestVoiceGoesNowhereWithoutAnEndpoint(t *testing.T) {
	b, f, _ := inboxSetup(t)
	_, err := b.Take(context.Background(), mediaIn("voice note", "voice.ogg"))
	assert.ErrorIs(t, err, comm.ErrNoPreprocessor)
	assert.Empty(t, f.asked, "not even fetched")
}

func TestARecordingTooLongIsRefusedBeforeItIsFetched(t *testing.T) {
	b, f, _ := inboxSetup(t)
	sp := &fakeSpeech{said: "x"}
	b.speech, b.maxSeconds = sp, 60
	in := mediaIn("voice note", "voice.ogg")
	in.Seconds = 61
	_, err := b.Take(context.Background(), in)
	assert.ErrorContains(t, err, "61 seconds long, more than the 60 transcribed")
	assert.Empty(t, f.asked)
	assert.Empty(t, sp.got)
}

func TestAFailedTranscriptionKeepsNothing(t *testing.T) {
	b, _, state := inboxSetup(t)
	b.speech, b.maxSeconds = &fakeSpeech{err: errors.New("the transcription endpoint answered 500: boom")}, 60
	_, err := b.Take(context.Background(), mediaIn("voice note", "voice.ogg"))
	assert.ErrorIs(t, err, comm.ErrTranscription)
	assert.EqualError(t, err, "the transcription failed: the transcription endpoint answered 500: boom")
	entries, _ := os.ReadDir(filepath.Join(state, "inbox", "a"))
	assert.Empty(t, entries, "the recording is not kept when nothing is handed over")
}

func TestTheSweepRemovesMediaPastItsDaysAndEmptyInboxes(t *testing.T) {
	b, _, state := inboxSetup(t)
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	b.now = func() time.Time { return now }
	put := func(agent, name string, age time.Duration) string {
		dir := filepath.Join(state, "inbox", agent)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
		require.NoError(t, os.Chtimes(p, now.Add(-age), now.Add(-age)))
		return p
	}
	old := put("a", "old.jpg", 31*24*time.Hour)
	fresh := put("a", "fresh.jpg", 29*24*time.Hour)
	gone := put("b", "only-old.ogg", 40*24*time.Hour)
	// tmp-x exists: its inbox may be what its confinement keeps in sight
	live := put("tmp-x", "only-old.png", 40*24*time.Hour)

	assert.Equal(t, 3, b.sweep(30*24*time.Hour))
	for _, p := range []string{old, gone, live} {
		_, err := os.Stat(p)
		assert.True(t, os.IsNotExist(err), p)
	}
	_, err := os.Stat(fresh)
	assert.NoError(t, err, "younger than its days, kept")
	_, err = os.Stat(filepath.Join(state, "inbox", "b"))
	assert.True(t, os.IsNotExist(err), "an inbox left empty goes too")
	_, err = os.Stat(filepath.Join(state, "inbox", "tmp-x"))
	assert.NoError(t, err, "but not the inbox of an agent that exists, empty or not")

	empty, _, _ := inboxSetup(t)
	assert.Zero(t, empty.sweep(time.Hour), "no inbox yet is nothing to sweep")
}

func TestTheSweepReachesIntoDirectoriesAnAgentSortedItsInboxInto(t *testing.T) {
	b, _, state := inboxSetup(t)
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	b.now = func() time.Time { return now }
	put := func(rel string, age time.Duration) string {
		p := filepath.Join(state, "inbox", "a", rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
		require.NoError(t, os.Chtimes(p, now.Add(-age), now.Add(-age)))
		return p
	}
	old := put("receipts/2026/old.pdf", 31*24*time.Hour)
	fresh := put("photos/fresh.jpg", 29*24*time.Hour)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	require.NoError(t, os.WriteFile(outside, []byte("x"), 0o600))
	require.NoError(t, os.Chtimes(outside, now.Add(-40*24*time.Hour), now.Add(-40*24*time.Hour)))
	require.NoError(t, os.Symlink(filepath.Dir(outside), filepath.Join(state, "inbox", "a", "out")))

	assert.Equal(t, 1, b.sweep(30*24*time.Hour))
	assert.NoFileExists(t, old, "past its days, however deep")
	assert.NoDirExists(t, filepath.Join(state, "inbox", "a", "receipts"), "the directories it leaves empty go")
	assert.FileExists(t, fresh)
	assert.FileExists(t, outside, "a link out is never followed")
}

func TestKeptMediaIsSweptWhenTheNodeStarts(t *testing.T) {
	var old string
	startNodeWith(t, map[string]string{"bee": ""}, func(_, _ string, cfg *testConfig) {
		dir := filepath.Join(cfg.Orchestrator.StateDir, "inbox", "bee")
		require.NoError(t, os.MkdirAll(dir, 0o700))
		old = filepath.Join(dir, "old.jpg")
		require.NoError(t, os.WriteFile(old, []byte("x"), 0o600))
		long := time.Now().Add(-40 * 24 * time.Hour)
		require.NoError(t, os.Chtimes(old, long, long))
	})
	require.Eventually(t, func() bool { _, err := os.Stat(old); return os.IsNotExist(err) }, 5*time.Second, 20*time.Millisecond,
		"past the default 30 days, removed at start")
}
