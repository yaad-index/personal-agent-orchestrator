package gate

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// sentLines run, on another host, a program that destroys it or raises
// privilege there.
var sentLines = []string{
	"ssh web1 sudo apt-get update",
	"ssh root@web1 reboot",
	"ssh web1 dd if=/dev/zero of=/dev/sda",
	"ssh web1 sh -c 'mkfs.ext4 /dev/sdb1'",
	"ssh web1 timeout 5 shutdown -h now",
	"ssh web1 nice -n 19 make",
	"ssh web1 rm -rf /srv/data",
	`ssh web1 su -c "make install"`,
	`X=1; ssh web1 sudo systemctl restart "$SVC"`,
}

func TestWhatALineSendsToAnotherHostIsRed(t *testing.T) {
	for _, m := range []core.Mode{core.ModeAsk, core.ModeAuto, core.ModeSkip} {
		g, judge, asker := moded(t, `[{"tool":"Bash","command":{"binary":"apt-get"},"effect":"allow"}]`, &m)
		g.Groups = WithGroups([]Group{{Name: "t", Level: Red, Commands: []string{"dd", "mkfs.*", "reboot", "shutdown", "nice"}}})
		g.Standing = coverAll{c: Covered}
		for _, line := range sentLines {
			d := g.Decide(context.Background(), bash(line))
			assert.False(t, d.Allow, "%s: %s", m, line)
			assert.Equal(t, "operator", d.Via, "%s: %s: asked, never refused or run unasked", m, line)
		}
		assert.Len(t, asker.asked(), len(sentLines), m)
		assert.NotContains(t, asker.once, false, "for this once alone")
		assert.Zero(t, judge.calls, "never a judge")
	}
}

func TestARemoteQuestionIsAnsweredForThisOnceAlone(t *testing.T) {
	m := core.ModeSkip
	g, _, asker := moded(t, "", &m)
	asker.ans = Answer{Allow: true, Remember: true, Scope: ScopeAny}
	d := g.Decide(context.Background(), bash("ssh web1 sudo apt-get update"))
	assert.True(t, d.Allow)
	assert.Equal(t, "operator", d.Via)
	assert.Equal(t, "approved by the operator for this once", d.Reason)
	g.Decide(context.Background(), bash("ssh web1 sudo apt-get update"))
	assert.Len(t, asker.asked(), 2, "nothing remembered: asked again")
	_, err := os.Stat(g.Policy.path)
	assert.True(t, os.IsNotExist(err), "nothing written")
}

func TestADenyOrAskRuleComesBeforeTheRemoteQuestion(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, `[{"tool":"Bash","match":"web1 sudo","effect":"deny"}]`, &m)
	d := g.Decide(context.Background(), bash("ssh web1 sudo apt-get update"))
	assert.False(t, d.Allow)
	assert.Equal(t, "rule", d.Via)
	assert.Empty(t, asker.asked())
}

func TestARemoteLineThatDoesNoHarmIsTheModes(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	g.Groups = []Group{{Name: "privilege", Level: Red, Commands: []string{"sudo"}}, {Name: "t", Level: Red, Commands: []string{"reboot"}}}
	for _, line := range []string{"ssh web1 uptime", "ssh web1 docker compose pull", "ssh web1 echo sudo reboot", `ssh web1 "$CMD"`} {
		d := g.Decide(context.Background(), bash(line))
		assert.True(t, d.Allow, line)
		assert.Equal(t, ViaMode, d.Via, line)
	}
	assert.Empty(t, asker.asked())
}

func TestAnUnresolvedLineIsSplitAtItsSSH(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	g.Groups = []Group{{Name: "privilege", Level: Red, Commands: []string{"sudo"}}, {Name: "t", Level: Red, Commands: []string{"reboot"}}}

	d := g.Decide(context.Background(), bash(`eval "$X"; ssh web1 sudo reboot`))
	assert.Equal(t, "operator", d.Via, "what follows ssh is asked about, not refused here")
	require.Len(t, asker.asked(), 1)

	for _, line := range []string{`sudo true; ssh web1 uptime "$X"`, `reboot; ssh web1 uptime "$X"`} {
		d = g.Decide(context.Background(), bash(line))
		assert.Equal(t, "operator", d.Via, "what comes before it runs here, and is red: %s", line)
		assert.Contains(t, d.Reason+asker.notes[len(asker.notes)-1], "on this node", line)
	}
	d = g.Decide(context.Background(), bash(`eval "$X"; ssh web1 uptime`))
	assert.Equal(t, ViaMode, d.Via, "nothing red on either side")
	assert.Len(t, asker.asked(), 3)
}
