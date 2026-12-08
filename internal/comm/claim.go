package comm

import (
	"context"
	"fmt"
)

// ReplyClaimRefused is the one answer to a claim that does not complete: it
// says nothing of why, so it tells no one which tokens or channels exist.
const ReplyClaimRefused = "pao: that claim was not accepted."

// Claim is a claim of one conversation as a channel (ADR-0083): the token a
// person posted there, the provider and conversation it was posted in, and the
// person the sender is bound to on that provider.
type Claim struct {
	Provider string
	// Conversation is the group's or topic's id, empty for a private
	// conversation with the provider's bot.
	Conversation string
	Subject      string
	Token        string
}

// Claimer completes a claim: it checks the token was issued for this
// conversation, on this provider, for this person as the channel's owner, and
// then defines the channel. It returns the channel's name.
type Claimer interface {
	Claim(ctx context.Context, c Claim) (channel string, err error)
}

// SetClaimer sets what completes a claim; nil refuses every claim.
func (l *Layer) SetClaimer(c Claimer) { l.claimer = c }

// receiveClaim takes a claim. Only a sender bound to a person may make one,
// and the claimer decides the rest. Every claim, completed or not, is recorded
// without its token.
func (l *Layer) receiveClaim(ctx context.Context, in ChannelInbound) (ChannelResult, error) {
	provider := l.providerOf(in.Channel)
	subject, ok := l.identity.Resolve(provider, in.Sender)
	if !ok || l.claimer == nil || in.Text == "" {
		return ChannelResult{Reply: ReplyClaimRefused}, l.reject(in, RecordClaim, "not accepted: no person, or no token", "")
	}
	conv := ""
	if in.Group {
		conv = in.Conversation
	}
	name, err := l.claimer.Claim(ctx, Claim{Provider: provider, Conversation: conv, Subject: subject, Token: in.Text})
	if err != nil {
		return ChannelResult{Reply: ReplyClaimRefused}, l.reject(in, RecordClaim, "not accepted: "+err.Error(), "")
	}
	return ChannelResult{Reply: claimedText(name)}, l.reject(in, RecordClaim, "claimed as channel "+name, "")
}

func claimedText(channel string) string {
	return fmt.Sprintf("pao: this conversation is channel %q now. It applies when pao next starts.", channel)
}
