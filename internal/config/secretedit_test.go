package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnAgentsSecretEntryReadsOnlyFromTheSecretsDirectory(t *testing.T) {
	pao, dir := folderNode(t, nil)
	s := NewStore(pao, Loader{}, nil)

	for _, file := range []string{"secrets/gh", "./secrets/sub/gh", filepath.Join(dir, "secrets", "gh")} {
		p, err := s.Propose(EditSecret(Create, "gh", "file: "+file+"\n"))
		require.NoError(t, err, file)
		tier, why := p.Tier()
		assert.Equal(t, NodeRoot, tier)
		assert.Contains(t, why, "it changes the secret entries")
	}
	for _, file := range []string{"secrets", "secrets/../pao.yaml", "../secrets/gh", "/etc/passwd", "state/token", filepath.Join(dir, "secretsx", "gh")} {
		_, err := s.Propose(EditSecret(Create, "gh", "file: "+file+"\n"))
		assert.ErrorContains(t, err, "outside the node's secrets directory", file)
	}
}

func TestASecretEntryIsCreatedEditedAndRemovedWhole(t *testing.T) {
	pao, _ := folderNode(t, nil)
	write(t, pao, paoHead+providerPool)
	s := NewStore(pao, Loader{}, nil)
	apply := func(c Change) {
		t.Helper()
		p, err := s.Propose(c)
		require.NoError(t, err)
		require.NotNil(t, p)
		_, err = s.Apply(p)
		require.NoError(t, err)
	}

	apply(EditSecret(Create, "gh", "file: secrets/gh\ninject: {hosts: [api.github.com], env: GH_TOKEN}\ntags: [ops]\n"))
	sec, ok := mustLoad(t, pao).Orchestrator.Secret("gh")
	require.True(t, ok, "the name is given by the tool's name")
	assert.Equal(t, []string{"api.github.com"}, sec.Inject.Hosts)
	_, err := s.Propose(EditSecret(Create, "gh", "env: GH\n"))
	assert.ErrorContains(t, err, "already exists")

	apply(EditSecret(Replace, "gh", "name: gh\nenv: GH_VALUE\n"))
	sec, _ = mustLoad(t, pao).Orchestrator.Secret("gh")
	assert.Equal(t, "GH_VALUE", sec.Env)
	assert.Nil(t, sec.Inject, "a replacement is whole")

	for text, want := range map[string]string{
		"name: other\nenv: X\n": "does not match",
		"env: X\nvalue: abc\n":  "value",
		"env: PAO_P1\n":         "already holds another of the node's credentials",
		"env: PAO_TOKEN\n":      "already holds another of the node's credentials",
	} {
		_, err := s.Propose(EditSecret(Replace, "gh", text))
		assert.ErrorContains(t, err, want, text)
	}
	_, err = s.Propose(EditSecret(Replace, "nope", "env: X\n"))
	assert.ErrorContains(t, err, "does not exist")

	apply(EditSecret(Remove, "gh", ""))
	_, ok = mustLoad(t, pao).Orchestrator.Secret("gh")
	assert.False(t, ok)
}

func TestAFileInTheSecretsDirectoryIsReadWithinIt(t *testing.T) {
	pao, dir := folderNode(t, nil)
	write(t, pao, paoHead+providerPool)
	s := NewStore(pao, Loader{}, nil)
	p, err := s.Propose(EditSecret(Create, "gh", "file: secrets/gh\n"))
	require.NoError(t, err)
	_, err = s.Apply(p)
	require.NoError(t, err)

	sec, ok := mustLoad(t, pao).Orchestrator.Secret("gh")
	require.True(t, ok)
	assert.Equal(t, filepath.Join(dir, "secrets"), sec.Confine)
	saved, err := s.SavedSecret("gh")
	require.NoError(t, err)
	assert.Equal(t, sec, saved, "the saved entry is resolved as the loaded one")

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "secrets"), 0o700))
	outside := filepath.Join(dir, "elsewhere")
	require.NoError(t, os.WriteFile(outside, []byte("v"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "secrets", "gh")))
	_, err = sec.ReadFile()
	require.Error(t, err, "a link out of the secrets directory is not followed")

	require.NoError(t, os.Remove(filepath.Join(dir, "secrets", "gh")))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "secrets", "gh"), []byte("v"), 0o600))
	b, err := sec.ReadFile()
	require.NoError(t, err)
	assert.Equal(t, "v", string(b))

	plain := Secret{Name: "op", File: outside}
	b, err = plain.ReadFile()
	require.NoError(t, err, "an operator's file elsewhere is read as before")
	assert.Equal(t, "v", string(b))
}
