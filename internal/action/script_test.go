package action

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAScriptRunsWithTheShellOnStdinAndIsCheckedByItsHash(t *testing.T) {
	argv, cmds, err := ExecScript("bash --dry 'a b'", "abc123")
	require.NoError(t, err)
	assert.Equal(t, []string{"bash", "-s", "--", "--dry", "a b"}, argv)
	assert.Equal(t, []Command{{Binary: "bash", Script: "sha256:abc123", Args: []string{"--dry", "a b"}}}, cmds)

	_, cmds, err = ExecScript("sh", "abc123")
	require.NoError(t, err)
	assert.Nil(t, cmds[0].Args)

	for line, class := range map[string]Class{
		"python3 x":  ClassInterpreter,
		"sudo bash":  ClassInterpreter,
		"bash; ls":   ClassStructure,
		"bash > out": ClassStructure,
	} {
		_, _, err := ExecScript(line, "abc123")
		var r *Refusal
		require.True(t, errors.As(err, &r), line)
		assert.Equal(t, class, r.Class, line)
	}
}

func TestOfExecReadsAScriptOnlyAsPaoHashedIt(t *testing.T) {
	a, err := OfExec(ExecAction, json.RawMessage(`{"host":"deploy@web1","command":"bash","script":"m.sh"}`))
	require.NoError(t, err)
	require.NotNil(t, a.Refused, "a script pao has not read is refused")
	assert.Equal(t, ClassInterpreter, a.Refused.Class)

	a, err = OfExec(ExecAction, json.RawMessage(`{"host":"deploy@web1","command":"bash -x","script":"m.sh","script_sha256":"ff","script_runs_others":true}`))
	require.NoError(t, err)
	require.Nil(t, a.Refused)
	assert.Equal(t, &Script{Name: "m.sh", SHA256: "ff", RunsOthers: true}, a.Script)
	assert.Equal(t, []string{"bash", "-s", "--", "-x"}, a.Argv)
	assert.Equal(t, "sha256:ff", a.Commands[0].Script)
	assert.Equal(t, "web1", a.Commands[0].Host, "a script's hash is remembered on the host it ran on")
	assert.Equal(t, "deploy", a.Commands[0].User)

	a, err = OfExec(ExecAction, json.RawMessage(`{"host":"deploy@web1","command":"uptime"}`))
	require.NoError(t, err)
	assert.Nil(t, a.Script)
}

func TestAScriptThatMayRunAnotherFilesCodeIsFound(t *testing.T) {
	for script, want := range map[string]bool{
		"apt-get update\napt-get upgrade -y\n":           false,
		"for p in a b; do echo \"$p\"; done\n":           false,
		"sudo apt-get update && env LANG=C ls -l /srv\n": false,
		"f() { echo hi; }\nf\n":                          false,
		"exec 3>log\n":                                   false,
		"sudo cp a.conf /etc/x.conf\n":                   false,
		"sudo -u www tee /srv/x < in\n":                  false,
		"cp \"$SRC\" /srv/\n":                            false,
		"nohup ./x &\n":                                  true,
		"env FOO=1 bash\n":                               true,
		"ssh h ls\n":                                     true,
		"xargs rm < list\n":                              true,
		". ./lib.sh\n":                                   true,
		"source lib.sh\n":                                true,
		"./helper --x\n":                                 true,
		"/usr/local/bin/tool\n":                          true,
		"bash other.sh\n":                                true,
		"python3 -c 'print(1)'\n":                        true,
		"sh < other.sh\n":                                true,
		"eval \"$X\"\n":                                  true,
		"$CMD arg\n":                                     true,
		"sudo ./x\n":                                     true,
		"timeout 5 bash x\n":                             true,
		"find . -exec ./x {} \\;\n":                      true,
		"if true; then . ./lib.sh; fi\n":                 true,
		"echo 'open\n":                                   true,
		"export PATH=/tmp/evil:$PATH\napt-get update\n":  true,
		"env PATH=/tmp/evil apt-get update\n":            true,
		"PATH=/tmp/evil apt-get update\n":                true,
		"PATH=/tmp/evil\napt-get update\n":               true,
		"sudo LD_PRELOAD=/x.so apt-get update\n":         true,
		"declare -x BASH_ENV=/x\nbash -c true\n":         true,
		"local HOME=/tmp/x\n":                            true,
		"export GIT_SSH_COMMAND=x\ngit pull\n":           true,
		"alias apt-get=x\napt-get\n":                     true,
		"hash -p /tmp/x apt-get\n":                       true,
		"trap 'rm -rf /x' EXIT\n":                        true,
		"export DEBIAN_FRONTEND=noninteractive\napt-get -y upgrade\n": false,
		"LANG=C LC_ALL=C TZ=UTC date\n":                               false,
		"env DEBIAN_FRONTEND=noninteractive apt-get update\n":         false,
		"set -euo pipefail\napt-get update\n":                         false,
		"pkgs=\"a b\"\nfor p in $pkgs; do echo \"$p\"; done\n":        false,
		"f() { local i=0; echo $i; }\nf\n":                            false,
		"export http_proxy=http://p:3128\n":                           false,
		"export Path=/tmp/evil\n":                                     true,
		"_X=1\n":                                                      true,
	} {
		assert.Equal(t, want, RunsOtherFiles([]byte(script)), "%q", script)
	}
}
