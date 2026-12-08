package comm

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// An agent's output in a turn with no origin, such as the turn of a task a
// trigger fired from the operator's page, reaches each person once: on the one
// channel pao reaches them on, never on every channel of theirs (ADR-0087).
func TestOutputWithNoOriginReachesItsPersonOnTheirOneChannel(t *testing.T) {
	l, id, chs := twoProviders(t)
	local := &recChannel{name: "local"}
	l.AddChannel(local)

	say(t, l, "the task's result")
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"the task's result"}}}, taken(chs),
		"the first of her channels, privately; not her group, not her other service, not bob")
	assert.Equal(t, []string{"the task's result"}, local.texts(), "and the channel no one owns, the node's own record")

	id.permission["alice"] = "dcdm"
	say(t, l, "again")
	assert.Equal(t, map[string]map[string][]string{"dcdm": {"od": {"again"}}}, taken(chs), "the channel she chose, alone")

	id.permission["alice"] = "team"
	say(t, l, "in the group")
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"in the group"}}}, taken(chs), "a group she chose")
}

// Where a person's one channel is another agent's, which never shows this
// agent's words, the output goes to the first of their channels that may show
// it, still once.
func TestOutputWithNoOriginGoesToTheFirstOfThePersonsChannelsThatShowsIt(t *testing.T) {
	l, id, chs := twoProviders(t)
	r := l.router.(*fakeRouter)
	r.agents["x"] = []string{"x"}
	l.SetDefaults(mapDefaults{"chat": "x", "bobdm": "b"})

	say(t, l, "hello")
	assert.Equal(t, map[string]map[string][]string{"dcdm": {"od": {"hello"}}}, taken(chs),
		"her first private channel that shows a's words, before her group")

	id.permission["alice"] = "chat"
	say(t, l, "chosen")
	assert.Equal(t, map[string]map[string][]string{"dcdm": {"od": {"chosen"}}}, taken(chs), "her chosen channel is x's, so not there")

	l.SetDefaults(mapDefaults{"chat": "x", "dcdm": "x", "bobdm": "b"})
	say(t, l, "group")
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"group"}}}, taken(chs), "her group, where nothing private of hers shows it")

	l.SetDefaults(mapDefaults{"chat": "x", "dcdm": "x", "team": "x", "bobdm": "b"})
	say(t, l, "nowhere")
	assert.Empty(t, taken(chs), "no channel of hers shows a's words, as before")
}

// A log channel shows its agent's output by its own binding and is never a
// person's one place for it, so the output still reaches them elsewhere.
func TestALogChannelIsNotThePlaceOutputWithNoOriginGoes(t *testing.T) {
	l, _, chs := twoProviders(t)
	l.SetLogChannels(func() map[string]string { return map[string]string{"chat": "a"} })
	say(t, l, "hello")
	assert.Equal(t, map[string]map[string][]string{"dcdm": {"od": {"hello"}}}, taken(chs),
		"her first channel that is not a log channel")

	r := l.router.(*fakeRouter)
	r.agents["x"] = []string{"x"}
	l.SetDefaults(mapDefaults{"chat": "a", "dcdm": "x", "bobdm": "b"})
	say(t, l, "group")
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"group"}}}, taken(chs),
		"her group: her only other private channel is x's, and the log channel is not a place")
}
