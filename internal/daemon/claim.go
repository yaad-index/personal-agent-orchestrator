package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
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
// one owner, on one provider (ADR-0058 point 2).
type where struct{ provider, target, owner string }

func whereOf(c config.Channel) where { return where{c.Provider, c.Target, c.Owner} }

// pendingClaim is a token issued for a channel and not yet posted.
type pendingClaim struct {
	at      where
	def     local.ChannelConfigJSON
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
// before it for that channel, and returns it with its expiry.
func (c *claimTokens) issue(def local.ChannelConfigJSON, at where) (string, time.Time, error) {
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
	exp := c.now().Add(claimTTL)
	c.by[def.Name] = pendingClaim{at: at, def: def, hash: sha256.Sum256([]byte(normalToken(token))), expires: exp}
	return token, exp, nil
}

// take uses the token posted by subject in conversation on provider, if it was
// issued for that conversation with subject as the owner, and has not expired.
// An empty conversation is a private one with the provider's bot. A token
// posted where or by whom it was not issued for is kept for its owner; a used
// or expired one is gone. No error names the token.
func (c *claimTokens) take(provider, conversation, subject, token string) (pendingClaim, error) {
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
	case p.at.owner != subject:
		return pendingClaim{}, fmt.Errorf("the token for channel %q was issued for %s to post, not %s", name, p.at.owner, subject)
	case !targetIs(p.at.target, conversation):
		return pendingClaim{}, fmt.Errorf("the token for channel %q was issued for another conversation", name)
	}
	delete(c.by, name)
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
// was issued for it, by this person as the channel's owner, and the channel it
// was issued for is then written to the managed file, as Put writes one. It
// applies when pao next starts.
func (a *channelConfigAPI) Claim(_ context.Context, c comm.Claim) (string, error) {
	p, err := a.claims.take(c.Provider, c.Conversation, c.Subject, c.Token)
	if err != nil {
		return "", err
	}
	if err := a.change(func(o config.Orchestrator, m *config.Managed) error {
		_, _, err := a.put(o, m, p.def)
		return err
	}); err != nil {
		return "", fmt.Errorf("channel %q could not be written: %w", p.def.Name, err)
	}
	return p.def.Name, nil
}
