package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
)

const (
	// claimTTL is how long a claim token can be posted.
	claimTTL = 10 * time.Minute
	// tokenAlphabet leaves out letters and digits read as one another.
	tokenAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	// tokenGroups and tokenGroup shape a token as three groups of four, 60
	// bits: only a person bound on the provider can try one at all.
	tokenGroups, tokenGroup = 3, 4
)

// where is the conversation a claim must be made in, by whom: one target, of
// one owner, on one provider (ADR-0058 point 2). An empty owner leaves it open:
// any known person may claim it (ADR-0128 point 4).
type where struct{ provider, target, owner string }

// open reports whether the claim names no owner.
func (w where) open() bool { return w.owner == "" }

// sameConversation reports whether two claims are for one conversation: a
// group or a topic on one provider. Private conversations are each person's.
func (w where) sameConversation(o where) bool {
	return w.target != config.TargetPrivate && w.provider == o.provider && w.target == o.target
}

func whereOf(c config.Channel) where { return where{c.Provider, c.Target, c.Owner} }

// pendingClaim is a token issued for a channel and not yet posted.
type pendingClaim struct {
	at      where
	def     apitypes.ChannelConfigJSON
	hash    [32]byte
	expires time.Time
}

// claimTokens holds the tokens issued, by channel name: one each, the latest.
// A token is used once, and is kept in memory only, so a restart ends them all.
type claimTokens struct {
	now func() time.Time
	mu  sync.Mutex
	by  map[string]pendingClaim
}

func newClaimTokens(now func() time.Time) *claimTokens {
	return &claimTokens{now: now, by: map[string]pendingClaim{}}
}

// issue makes a new token for the channel def defines, at at, replacing any
// before it for that channel or that conversation, and returns it with its
// expiry.
func (c *claimTokens) issue(def apitypes.ChannelConfigJSON, at where) (string, time.Time, error) {
	b := make([]byte, tokenGroups*tokenGroup)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	parts := make([]string, tokenGroups)
	for i := range parts {
		p := b[i*tokenGroup : (i+1)*tokenGroup]
		for j := range p {
			p[j] = tokenAlphabet[int(p[j])%len(tokenAlphabet)]
		}
		parts[i] = string(p)
	}
	token := strings.Join(parts, "-")
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	exp := now.Add(claimTTL)
	// A personal request cannot cancel another caller's pending claim.
	if def.AddedBy != "" {
		for n, p := range c.by {
			if (n == def.Name || p.at.sameConversation(at)) && p.def.AddedBy != def.AddedBy && now.Before(p.expires) {
				return "", time.Time{}, apitypes.ErrConflict
			}
		}
	}
	for n, p := range c.by {
		if p.at.sameConversation(at) {
			delete(c.by, n)
		}
	}
	c.by[def.Name] = pendingClaim{at: at, def: def, hash: sha256.Sum256([]byte(normalToken(token))), expires: exp}
	return token, exp, nil
}

// take uses the token posted by subject in conversation on provider, if it was
// issued for that conversation with subject as the owner, or with its owner
// left open and subject no agent, and has not expired. An open token's channel
// is returned with subject as its owner. A token refused to an agent is kept
// for the person who may claim it.
// An empty conversation is a private one with the provider's bot. A token
// posted where or by whom it was not issued for is kept for its owner; a used
// or expired one is gone. No error names the token.
func (c *claimTokens) take(provider, conversation, subject string, agent bool, token string) (pendingClaim, error) {
	h := sha256.Sum256([]byte(normalToken(token)))
	c.mu.Lock()
	defer c.mu.Unlock()
	name, found := "", false
	for n, p := range c.by {
		// every pending claim is compared, so the time taken does not say
		// which one matched
		if subtle.ConstantTimeCompare(h[:], p.hash[:]) == 1 {
			name, found = n, true
		}
	}
	if !found {
		return pendingClaim{}, errors.New("no token issued is that one")
	}
	p := c.by[name]
	switch {
	case c.now().After(p.expires):
		delete(c.by, name)
		return pendingClaim{}, fmt.Errorf("the token for channel %q has expired", name)
	case p.at.provider != provider:
		return pendingClaim{}, fmt.Errorf("the token for channel %q was issued for provider %q", name, p.at.provider)
	case !p.at.open() && p.at.owner != subject:
		return pendingClaim{}, fmt.Errorf("the token for channel %q was issued for %s to post, not %s", name, p.at.owner, subject)
	case !targetIs(p.at.target, conversation):
		return pendingClaim{}, fmt.Errorf("the token for channel %q was issued for another conversation", name)
	case p.at.open() && agent:
		return pendingClaim{}, fmt.Errorf("the token for channel %q was posted by agent %q, and only a person claims", name, subject)
	}
	delete(c.by, name)
	if p.at.open() {
		p.def.Owner = subject
	}
	return p, nil
}

// targetIs reports whether a channel's target is the conversation a claim was
// posted in: the owner's private conversation with the bot, or the group or
// topic by its id.
func targetIs(target, conversation string) bool {
	if target == config.TargetPrivate {
		return conversation == ""
	}
	return conversation != "" && target == conversation
}

// normalToken reads a token as posted: any case, with or without its dashes
// or spaces.
func normalToken(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToUpper(strings.TrimSpace(s)))
}

// sendersOn lists the sender ids bound to a subject on a provider.
func sendersOn(ids *identity.Store) func(provider, subject string) ([]string, error) {
	return func(provider, subject string) ([]string, error) {
		bs, err := ids.Bindings(subject)
		if err != nil {
			return nil, err
		}
		var out []string
		for _, b := range bs {
			if b.Channel == provider {
				out = append(out, b.Sender)
			}
		}
		return out, nil
	}
}

// Claim completes a claim posted in a conversation (comm.Claimer): the token
// was issued for it, by this person as the channel's owner or with its owner
// left open, and the channel it was issued for is then written to the managed
// file, as Put writes one. It applies when pao next starts. An open claim is
// made only by a person, never an agent, and never takes a channel that
// exists (ADR-0128 points 5 and 6). A channel whose owner changes has what
// its former owner bound to it cleared (point 3): the change is recorded
// before it is written, and a clearing that fails here is finished when pao
// next starts, which is when the new owner takes the channel.
func (a *channelConfigAPI) Claim(_ context.Context, c comm.Claim) (string, error) {
	agent := a.isAgent != nil && a.isAgent(c.Subject)
	p, err := a.claims.take(c.Provider, c.Conversation, c.Subject, agent, c.Token)
	if err != nil {
		return "", err
	}
	var before *config.Channel
	if err := a.change(func(o config.Orchestrator, m *config.Managed) error {
		if p.def.AddedBy != "" {
			if err := personalClaimAllowed(o, m, p.def); err != nil {
				return err
			}
		}
		if i := slices.IndexFunc(o.Channels, func(x config.Channel) bool { return x.Name == p.def.Name }); i >= 0 {
			if p.at.open() {
				return fmt.Errorf("channel %q exists, and an open claim never takes a channel", p.def.Name)
			}
			was := o.Channels[i]
			before = &was
			if was.Owner != p.def.Owner && a.pending != nil {
				if err := a.pending.begin(was, p.def.Owner); err != nil {
					return err
				}
			}
		}
		_, _, err := a.put(o, m, p.def)
		return err
	}); err != nil {
		return "", fmt.Errorf("channel %q could not be written: %w", p.def.Name, err)
	}
	if before != nil && before.Owner != p.def.Owner && a.ownerChanged != nil {
		if err := a.ownerChanged(*before, p.def.Owner); err != nil {
			slog.Warn("what a channel's former owner bound to it is not all cleared yet; the rest is cleared when pao next starts", "channel", p.def.Name, "owner", p.def.Owner, "error", err)
			return p.def.Name, nil
		}
		if a.pending != nil {
			if err := a.pending.done(p.def.Name); err != nil {
				slog.Warn("a finished change of a channel's owner could not be forgotten; it is checked again when pao next starts", "channel", p.def.Name, "error", err)
			}
		}
	}
	return p.def.Name, nil
}
