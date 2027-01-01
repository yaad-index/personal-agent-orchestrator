package daemon

import (
	"context"
	"errors"
	"log/slog"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// chatChannels is the channel store as the chat commands reach it: the
// channel configuration, whose errors become a chat reply only in words pao
// wrote for it. An error from reading, checking or writing the configuration
// can name its files by their absolute paths, and where in them; that is the
// admin's to read in the node's log, not a chat's (the admin API keeps it).
type chatChannels struct {
	*channelConfigAPI
}

func (c chatChannels) List(ctx context.Context) (apitypes.ChannelConfigListJSON, error) {
	l, err := c.channelConfigAPI.List(ctx)
	return l, forChat(err)
}

func (c chatChannels) Put(ctx context.Context, def apitypes.ChannelConfigJSON, forPerson string) error {
	return forChat(c.channelConfigAPI.Put(ctx, def, forPerson))
}

func (c chatChannels) IssueClaim(ctx context.Context, def apitypes.ChannelConfigJSON, forPerson string) (apitypes.ClaimTokenJSON, error) {
	t, err := c.channelConfigAPI.IssueClaim(ctx, def, forPerson)
	return t, forChat(err)
}

func (c chatChannels) Delete(ctx context.Context, name, forPerson string) error {
	return forChat(c.channelConfigAPI.Delete(ctx, name, forPerson))
}

// wouldNotLoad is a change the configuration refused: with it, the
// configuration would not load, or a channel's adapter would not accept it.
// Its text is the configuration's, which names files and places in them.
type wouldNotLoad struct{ err error }

func (e wouldNotLoad) Error() string { return e.err.Error() }
func (e wouldNotLoad) Unwrap() error { return e.err }

// The words a chat is given for an error whose own text is not pao's.
const (
	refusedForChat    = "the configuration would not load with this change, so nothing was written; the admin can read why in the node's log"
	unreadableForChat = "the channel configuration could not be read or written; the admin can read why in the node's log"
)

// chatError is an error as a chat is told it: in fixed words, while what it
// is (errors.Is) is still the error's.
type chatError struct {
	text string
	err  error
}

func (e chatError) Error() string { return e.text }
func (e chatError) Unwrap() error { return e.err }

// forChat is err in words a chat may be given. A refusal pao words itself (no
// such channel, a conflict, a forbidden change, a bad request) keeps its text.
// A change the configuration refused, and any other error (reading or writing
// a file, the ledger, the identity store), is given in fixed words, and its
// text is logged on the node for the admin.
func forChat(err error) error {
	if err == nil {
		return nil
	}
	var refused wouldNotLoad
	switch {
	case errors.As(err, &refused):
		slog.Warn("a channel change from chat was refused by the configuration", "error", err)
		return chatError{refusedForChat, err}
	case errors.Is(err, apitypes.ErrNotFound), errors.Is(err, apitypes.ErrConflict),
		errors.Is(err, apitypes.ErrForbidden), errors.Is(err, apitypes.ErrBadRequest):
		return err
	}
	slog.Warn("a channel command from chat failed", "error", err)
	return chatError{unreadableForChat, err}
}
