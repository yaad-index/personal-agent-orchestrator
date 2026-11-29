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

func TestAnExecToolIsNamedByItsGrantTag(t *testing.T) {
	assert.Equal(t, "exec__web1-pkg", ExecTool("web1-pkg"))
	tag, ok := ExecTag("pao." + ExecTool("web1-pkg"))
	assert.True(t, ok)
	assert.Equal(t, "web1-pkg", tag)
	for _, tool := range []string{"pao.exec__", "Bash", "exec__web1", "pao.ha__x"} {
		_, ok := ExecTag(tool)
		assert.False(t, ok, tool)
	}
}

func TestOfExecReadsTheCommandFromTheInput(t *testing.T) {
	a, err := OfExec("pao.exec__w", json.RawMessage(`{"command":"uptime -p"}`))
	require.NoError(t, err)
	assert.Equal(t, []string{"uptime", "-p"}, a.Argv)
	assert.Equal(t, [][]string{{"uptime", "-p"}}, argvs(a.Commands))
	assert.Nil(t, a.Refused)

	a, err = OfExec("pao.exec__w", json.RawMessage(`{"cmd":"uptime"}`))
	require.NoError(t, err)
	require.NotNil(t, a.Refused)
	assert.Equal(t, ClassSyntax, a.Refused.Class)

	a, err = OfExec("pao.exec__w", json.RawMessage(`{"command":"a; b"}`))
	require.NoError(t, err)
	assert.Equal(t, ClassStructure, a.Refused.Class)
	assert.Nil(t, a.Argv)

	_, err = OfExec("pao.exec__w", json.RawMessage(`{`))
	assert.Error(t, err)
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
