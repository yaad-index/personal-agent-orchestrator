package main

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

func TestReloadPrintsWhatItAppliedAndItsNotes(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, apitypes.ReloadJSON{Applied: []string{"Gate", "Tags"}, Notes: []string{"a note"}})
	})
	var out bytes.Buffer
	require.NoError(t, ReloadCmd{NodeFlags: s.flags(t)}.run(&out))
	assert.Equal(t, "POST /v1/reload", s.path)
	assert.Equal(t, "reloaded: Gate, Tags\nnote: a note\n", out.String())
}

func TestReloadThatChangesNothingSaysSo(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, apitypes.ReloadJSON{Applied: []string{}, Notes: []string{}})
	})
	var out bytes.Buffer
	require.NoError(t, ReloadCmd{NodeFlags: s.flags(t)}.run(&out))
	assert.Equal(t, "reloaded: nothing changed\n", out.String())
}

func TestARefusedReloadIsAnErrorWithItsReason(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "it changes Listen"})
	})
	err := ReloadCmd{NodeFlags: s.flags(t)}.run(&bytes.Buffer{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "it changes Listen")
}
