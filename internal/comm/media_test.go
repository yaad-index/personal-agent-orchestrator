package comm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// fakeMedia takes media as told and records what it was asked.
type fakeMedia struct {
	err   error
	asked []MediaInbound
	// onTake, when set, runs as the media is taken.
	onTake func()
}

func (f *fakeMedia) Take(_ context.Context, in MediaInbound) (MediaTaken, error) {
	f.asked = append(f.asked, in)
	if f.onTake != nil {
		f.onTake()
	}
	if f.err != nil {
		return MediaTaken{}, f.err
	}
	return MediaTaken{Text: "[photo: /inbox/a/p.jpg]\n" + in.Caption, Attachment: core.Attachment{Name: "photo.jpg", MIME: "image/jpeg", Ref: "/inbox/a/p.jpg"}}, nil
}

func photoIn(caption string) ChannelInbound {
	return ChannelInbound{Channel: "chat", Provider: "tg", Sender: "op", Media: "photo", Text: caption, Raw: "[photo] " + caption,
		Attachment: &core.Attachment{Name: "photo.jpg", MIME: "image/jpeg", Ref: "file-1"}, Size: 1234, Seconds: 5}
}

func TestMediaGoesToTheChannelsAgentAsWhatItsTakerSays(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	m := &fakeMedia{}
	l.SetMedia(m)
	ops := &cmdOps{}
	l.SetCommands(ops)
	res, err := l.ReceiveFromChannel(context.Background(), photoIn("/pao agents"))
	require.NoError(t, err)
	require.NotNil(t, res.Delivery)
	assert.Empty(t, res.Reply)
	require.Len(t, m.asked, 1)
	assert.Equal(t, MediaInbound{Channel: "chat", Provider: "tg", Agent: "a", Kind: "photo",
		Attachment: core.Attachment{Name: "photo.jpg", MIME: "image/jpeg", Ref: "file-1"}, Size: 1234, Seconds: 5, Caption: "/pao agents"}, m.asked[0],
		"taken for the channel's own agent")
	require.Len(t, r.routed, 1)
	assert.Equal(t, "[alice]: [photo: /inbox/a/p.jpg]\n/pao agents", r.routed[0].Line(), "the agent reads where to open it, and the caption")
	assert.Equal(t, []core.Attachment{{Name: "photo.jpg", MIME: "image/jpeg", Ref: "/inbox/a/p.jpg"}}, r.routed[0].Attachments)
	assert.Empty(t, ops.calls, "a caption is never run as a command")
	assert.Empty(t, rc.got, "nothing rejected")
}

func TestMediaWhereThereIsNoAgentIsRefusedAndNotTaken(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	l.SetDefaults(mapDefaults{})
	m := &fakeMedia{}
	l.SetMedia(m)
	res, err := l.ReceiveFromChannel(context.Background(), photoIn(""))
	require.NoError(t, err)
	assert.Equal(t, fmt.Sprintf(ReplyMediaNoAgent, "photo"), res.Reply)
	assert.Empty(t, m.asked, "nothing fetched for no one")
	assert.Empty(t, r.routed)
	require.Len(t, rc.got, 1)
	assert.Equal(t, "no agent for a photo", rc.got[0].reason)
}

func TestMediaATakerCannotTakeIsRefusedWithWhy(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		reply  string
		reason string
	}{
		"no preprocessor": {ErrNoPreprocessor, fmt.Sprintf(ReplyNoPreprocessor, "photo"), "no preprocessor for a photo"},
		"failed":          {errors.New("it is 30 MB"), fmt.Sprintf(ReplyMediaFailed, "photo", "it is 30 MB"), "photo not taken: it is 30 MB"},
	} {
		l, r, _, rc := chanSetup(t)
		l.SetMedia(&fakeMedia{err: c.err})
		res, err := l.ReceiveFromChannel(context.Background(), photoIn(""))
		require.NoError(t, err, name)
		assert.Equal(t, c.reply, res.Reply, name)
		assert.Empty(t, r.routed, name)
		require.Len(t, rc.got, 1, name)
		assert.Equal(t, c.reason, rc.got[0].reason, name)
	}
}

func TestMediaWithNothingToFetchIsRefusedAsBefore(t *testing.T) {
	l, r, _, _ := chanSetup(t)
	m := &fakeMedia{}
	l.SetMedia(m)
	in := photoIn("")
	in.Media, in.Attachment = "sticker", nil
	res, err := l.ReceiveFromChannel(context.Background(), in)
	require.NoError(t, err)
	assert.Equal(t, fmt.Sprintf(ReplyNoPreprocessor, "sticker"), res.Reply)
	assert.Empty(t, m.asked)
	assert.Empty(t, r.routed)
}

func TestTheTextSentWithRefusedMediaStillReachesTheAgentWithANote(t *testing.T) {
	tooLarge := errors.New("it is 25.0 MB, more than the 20 MB this node takes")
	for name, c := range map[string]struct {
		err    error
		reply  string
		note   string
		reason string
	}{
		"too large": {tooLarge, fmt.Sprintf(ReplyMediaFailed, "photo", tooLarge) + ReplyCaptionPassed,
			"[a photo was sent with this and not passed on: it is 25.0 MB, more than the 20 MB this node takes]", "photo not taken: " + tooLarge.Error()},
		"no preprocessor": {ErrNoPreprocessor, fmt.Sprintf(ReplyNoPreprocessor, "photo") + ReplyCaptionPassed,
			"[a photo was sent with this and not passed on: pao cannot take one here yet]", "no preprocessor for a photo"},
	} {
		l, r, _, rc := chanSetup(t)
		l.SetMedia(&fakeMedia{err: c.err})
		ops := &cmdOps{}
		l.SetCommands(ops)
		res, err := l.ReceiveFromChannel(context.Background(), photoIn("  /pao agents  "))
		require.NoError(t, err, name)
		assert.Equal(t, c.reply, res.Reply, name+": the sender is told the file was refused, and its text passed on")
		require.NotNil(t, res.Delivery, name)
		require.Len(t, r.routed, 1, name)
		assert.Equal(t, "[alice]: "+c.note+"\n/pao agents", r.routed[0].Line(), name+": the agent reads what was not passed on, then the text")
		assert.Empty(t, r.routed[0].Attachments, name)
		assert.Empty(t, ops.calls, name+": a caption is never run as a command")
		require.Len(t, rc.got, 1, name+": the refusal is recorded")
		assert.Equal(t, c.reason, rc.got[0].reason, name)
	}
}

func TestRefusedMediaWithOnlySpaceForTextReachesNoAgent(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	l.SetMedia(&fakeMedia{err: errors.New("it is 25.0 MB")})
	res, err := l.ReceiveFromChannel(context.Background(), photoIn(" \n "))
	require.NoError(t, err)
	assert.Equal(t, fmt.Sprintf(ReplyMediaFailed, "photo", "it is 25.0 MB"), res.Reply, "no text is said to be passed on")
	assert.Nil(t, res.Delivery)
	assert.Empty(t, r.routed)
	assert.Len(t, rc.got, 1)
}

func TestRefusedMediaWhoseTextCannotBeDeliveredSaysSo(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	// the agent is gone by the time its text would be delivered
	l.SetMedia(&fakeMedia{err: errors.New("it is 25.0 MB"), onTake: func() { delete(r.agents, "a") }})
	res, err := l.ReceiveFromChannel(context.Background(), photoIn("look"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(res.Reply, fmt.Sprintf(ReplyMediaFailed, "photo", "it is 25.0 MB")+" Its text was not passed on either: "), res.Reply)
	assert.Nil(t, res.Delivery)
	assert.Empty(t, r.routed)
	require.Len(t, rc.got, 1)
	assert.Equal(t, "photo not taken: it is 25.0 MB", rc.got[0].reason)
}

func TestVoiceRefusalsNeverDeliverTheCaption(t *testing.T) {
	l, _, _, rc := chanSetup(t)
	m := &fakeMedia{err: ErrTranscription}
	l.SetMedia(m)
	in := ChannelInbound{Channel: "chat", Sender: "plain", Media: "voice note", Text: "caption", Attachment: &core.Attachment{Name: "note.ogg"}}
	res, err := l.ReceiveFromChannel(context.Background(), in)
	require.NoError(t, err)
	assert.Empty(t, m.asked)
	assert.Nil(t, res.Delivery)
	assert.Contains(t, rc.got[0].reason, "not the channel's owner")

	in.Sender = "op"
	res, err = l.ReceiveFromChannel(context.Background(), in)
	require.NoError(t, err)
	assert.Nil(t, res.Delivery)
	assert.Contains(t, res.Reply, "the transcription failed")
}
