package nodeadmin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// TestATagRequiredByAnotherCannotBeRemoved pins #613 through the tag tools:
// a tag may require a defined tag, and one another requires stays until the
// requirement is dropped.
func TestATagRequiredByAnotherCannotBeRemoved(t *testing.T) {
	f := newFixture(t)
	ctx, admin := context.Background(), access.Agent("admin")
	_, err := f.svc.Write(ctx, admin, "create_tag", config.EditTag(config.Create, "forge", "{}"))
	require.NoError(t, err)
	_, err = f.svc.Write(ctx, admin, "create_tag", config.EditTag(config.Create, "github", "requires: [nope]\n"))
	assert.ErrorContains(t, err, `undefined tag "nope"`)
	_, err = f.svc.Write(ctx, admin, "create_tag", config.EditTag(config.Create, "github", "requires: [forge]\n"))
	require.NoError(t, err)
	assert.Contains(t, f.read(t), "requires:")

	_, err = f.svc.Write(ctx, admin, "remove_tag", config.EditTag(config.Remove, "forge", ""))
	assert.ErrorContains(t, err, `tags.github.requires: undefined tag "forge"`)
	_, err = f.svc.Write(ctx, admin, "edit_tag", config.EditTag(config.Replace, "github", "{}"))
	require.NoError(t, err)
	_, err = f.svc.Write(ctx, admin, "remove_tag", config.EditTag(config.Remove, "forge", ""))
	require.NoError(t, err)
}
