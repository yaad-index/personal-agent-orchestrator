package daemon

import (
	"context"
	"regexp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// chatChannels is the channel store as the chat commands reach it: the
// channel configuration, whose errors are scrubbed before they become a chat
// reply. A configuration error names the files it was found in by their
// absolute paths, and where in them; that is the admin's to read on the node,
// not a chat's (the admin API keeps it).
type chatChannels struct {
	*channelConfigAPI
}

func (c chatChannels) Put(ctx context.Context, def apitypes.ChannelConfigJSON, forPerson string) error {
	return scrubbed(c.channelConfigAPI.Put(ctx, def, forPerson))
}

func (c chatChannels) IssueClaim(ctx context.Context, def apitypes.ChannelConfigJSON, forPerson string) (apitypes.ClaimTokenJSON, error) {
	t, err := c.channelConfigAPI.IssueClaim(ctx, def, forPerson)
	return t, scrubbed(err)
}

func (c chatChannels) Delete(ctx context.Context, name, forPerson string) error {
	return scrubbed(c.channelConfigAPI.Delete(ctx, name, forPerson))
}

var (
	// absPath is an absolute path; its last element is kept.
	absPath = regexp.MustCompile(`(^|[\s("'])/(?:[^\s:"'/]+/)*([^\s:"'/]+)`)
	// fileAt is a configuration file and where in it an error is, as
	// "managed.yaml: channels[2].groups[0]: ", left out whole.
	fileAt = regexp.MustCompile(`(?:^|\b)[^\s:"'/]+\.ya?ml(?:: [a-z_]+\[\d+\](?:\.[a-z_]+\[\d+\])*)?: `)
)

// scrub is text with no file's absolute path and no location in a
// configuration file.
func scrub(text string) string {
	return fileAt.ReplaceAllString(absPath.ReplaceAllString(text, "${1}${2}"), "")
}

// scrubbedError is an error whose text is scrubbed; what it is (errors.Is)
// is still the error's.
type scrubbedError struct{ err error }

func (e scrubbedError) Error() string { return scrub(e.err.Error()) }
func (e scrubbedError) Unwrap() error { return e.err }

// scrubbed is err with its text scrubbed, or nil.
func scrubbed(err error) error {
	if err == nil {
		return nil
	}
	return scrubbedError{err}
}
