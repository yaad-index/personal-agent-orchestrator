package action

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheExecToolRunsOneSimpleCommandAsResolved(t *testing.T) {
	argv, cmds, err := Exec(`sudo apt-get install -y "nginx"`)
	require.NoError(t, err)
	assert.Equal(t, []string{"sudo", "apt-get", "install", "-y", "nginx"}, argv, "run as written")
	require.Len(t, cmds, 1)
	assert.True(t, cmds[0].Sudo)
	assert.Equal(t, "apt-get", cmds[0].Binary, "checked as what sudo runs")

	argv, cmds, err = Exec(`sh -c 'apt-get update && apt-get upgrade -y'`)
	require.NoError(t, err)
	assert.Equal(t, []string{"sh", "-c", "apt-get update && apt-get upgrade -y"}, argv, "one argv")
	assert.Equal(t, [][]string{{"apt-get", "update"}, {"apt-get", "upgrade", "-y"}}, argvs(cmds), "every command it runs is checked")
}

func TestTheExecToolRefusesAnythingButOneSimpleCommand(t *testing.T) {
	for line, c := range map[string]struct {
		class     Class
		component string
	}{
		"a; b":       {ClassStructure, ""},
		"a && b":     {ClassStructure, ""},
		"a | b":      {ClassStructure, ""},
		"a > out":    {ClassStructure, ""},
		"a &":        {ClassStructure, ""},
		"! a":        {ClassStructure, ""},
		"FOO=1 a":    {ClassStructure, "FOO"},
		"ssh h ls":   {ClassSSH, "ssh"},
		"echo $X":    {ClassExpansion, "$X"},
		"curl x":     {"", ""},
		"bash":       {ClassInterpreter, "bash"},
		"(a)":        {ClassStructure, ""},
		"":           {ClassStructure, ""},
		"echo 'open": {ClassSyntax, ""},
	} {
		_, _, err := Exec(line)
		if c.class == "" {
			assert.NoError(t, err, line)
			continue
		}
		var r *Refusal
		require.True(t, errors.As(err, &r), "%s: %v", line, err)
		assert.Equal(t, c.class, r.Class, line)
		assert.Equal(t, c.component, r.Component, line)
	}
}

func TestTheRemovedPerGrantToolsAreKnownByName(t *testing.T) {
	assert.Equal(t, "pao.exec", ExecAction)
	for _, tool := range []string{"pao.exec__web1-pkg", "exec__web1"} {
		assert.True(t, LegacyExec(tool), tool)
	}
	for _, tool := range []string{"pao.exec__", "exec__", "pao.exec", "exec", "Bash", "pao.ha__x", "pao.execx__y"} {
		assert.False(t, LegacyExec(tool), tool)
	}
}

func TestOfExecReadsTheHostAndTheCommandFromTheInput(t *testing.T) {
	a, err := OfExec(ExecAction, json.RawMessage(`{"command":"uptime -p","host":"deploy@web1"}`))
	require.NoError(t, err)
	assert.Equal(t, []string{"uptime", "-p"}, a.Argv)
	assert.Equal(t, [][]string{{"uptime", "-p"}}, argvs(a.Commands))
	assert.Equal(t, &Target{User: "deploy", Host: "web1"}, a.Target)
	assert.Equal(t, "web1", a.Commands[0].Host, "the commands run on the host named")
	assert.Equal(t, "deploy", a.Commands[0].User)
	assert.Nil(t, a.Refused)

	a, err = OfExec(ExecAction, json.RawMessage(`{"cmd":"uptime","host":"deploy@web1"}`))
	require.NoError(t, err)
	require.NotNil(t, a.Refused)
	assert.Equal(t, ClassSyntax, a.Refused.Class)

	a, err = OfExec(ExecAction, json.RawMessage(`{"command":"a; b","host":"deploy@web1"}`))
	require.NoError(t, err)
	assert.Equal(t, ClassStructure, a.Refused.Class)
	assert.Nil(t, a.Argv)
	assert.NotNil(t, a.Target, "the host is read even where the command is not")

	_, err = OfExec(ExecAction, json.RawMessage(`{`))
	assert.Error(t, err)
}

func TestAnExecCallThatNamesNoHostIsRefusedAndPointedAtTheShell(t *testing.T) {
	for name, in := range map[string]string{
		"none":          `{"command":"uptime"}`,
		"empty":         `{"command":"uptime","host":""}`,
		"not a string":  `{"command":"uptime","host":7}`,
		"no user":       `{"command":"uptime","host":"web1"}`,
		"bad host":      `{"command":"uptime","host":"u@a b"}`,
		"not an object": `"uptime"`,
	} {
		a, err := OfExec(ExecAction, json.RawMessage(in))
		require.NoError(t, err, name)
		require.NotNil(t, a.Refused, name)
		assert.Nil(t, a.Target, name)
		assert.Nil(t, a.Commands, name)
		if name == "none" || name == "empty" {
			assert.Equal(t, ClassNoHost, a.Refused.Class, name)
			assert.Contains(t, a.Refused.Error(), ShellTool, name)
		}
	}
}

func TestAtPlacesCommandsOnTheGrantsHost(t *testing.T) {
	_, cmds, err := Exec("uptime")
	require.NoError(t, err)
	at := At(cmds, "web1", "deploy")
	assert.Equal(t, "web1", at[0].Host)
	assert.Equal(t, "deploy", at[0].User)
	assert.Empty(t, cmds[0].Host, "the original is left as it was")
	assert.Equal(t, Admitted, Check(at, []Grant{pkg()}).Effect)
}
