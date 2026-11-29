package comm

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// fakeMedia takes media as told and records what it was asked.
type fakeMedia struct {
	err   error
	asked []MediaInbound
}

func (f *fakeMedia) Take(_ context.Context, in MediaInbound) (MediaTaken, error) {
	f.asked = append(f.asked, in)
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
