package daemon

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

func TestASecretsTagsAreTheTagsATaskMustCarryOneOfToNameIt(t *testing.T) {
	o := config.Orchestrator{Secrets: []config.Secret{
		{Name: "review-token", File: "/s/review", Tags: []string{"review"}},
		{Name: "report-api", Env: "PAO_SECRET_REPORT"},
	}}
	tags := taskSecretTags(fixed(o))
	assert.Equal(t, []string{"review"}, tags("review-token"))
	assert.Empty(t, tags("report-api"), "a secret that sets none leaves it to any task")
	assert.Empty(t, tags("nope"))
}
