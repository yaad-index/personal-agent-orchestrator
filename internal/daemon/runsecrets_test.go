package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/runsecret"
)

func TestAHostlessSecretIsGivenToEachAgentCarryingOneOfItsTags(t *testing.T) {
	o := config.Orchestrator{Secrets: []config.Secret{
		{Name: "deploy-key", File: "/k", Tags: []string{"ops", "release"}},
		{Name: "open-key", Env: "OPEN"},
		{Name: "api", Env: "API", Inject: &config.SecretInject{Hosts: []string{"api.example.org"}, Env: "API_TOKEN"}},
		{Name: "speech-key", Env: "SPEECH"},
	}, Speech: &config.Speech{Secret: "speech-key"}}
	f := fileSecretsOf(o)
	assert.Equal(t, []string{"deploy-key", "open-key"}, f.names(), "an injected secret is a placeholder, and the transcription endpoint's is its own")
	assert.Equal(t, []string{"deploy-key", "open-key"}, f.granted([]string{"release"}))
	assert.Equal(t, []string{"open-key"}, f.granted([]string{"lights"}), "a secret with no tags is every agent's")
}

// TestAGrantOrARevocationIsInStepWithNoRelaunch pins ADR-0109 point 1 for a
// hostless secret: the file follows the tags the agent carries now.
func TestAGrantOrARevocationIsInStepWithNoRelaunch(t *testing.T) {
	store := &runsecret.Store{Dir: filepath.Join(t.TempDir(), "run-secrets"), Resolve: func(string) ([]byte, error) { return []byte("v"), nil }}
	f := fileSecrets{"deploy-key": {"ops"}}
	require.NoError(t, store.Open("bee"))
	tags := []string{"lights"}
	carried := func(string) []string { return tags }
	last := map[string]string{}
	path := filepath.Join(store.Dir, "bee", "deploy-key")

	syncSecrets(store, f, carried, last)
	assert.NoFileExists(t, path, "it carries no tag of the secret")
	tags = []string{"lights", "ops"}
	syncSecrets(store, f, carried, last)
	b, err := os.ReadFile(path)
	require.NoError(t, err, "granted: in place on the next pass")
	assert.Equal(t, "v", string(b))
	tags = []string{"lights"}
	syncSecrets(store, f, carried, last)
	assert.NoFileExists(t, path, "revoked: gone on the next pass")
}
