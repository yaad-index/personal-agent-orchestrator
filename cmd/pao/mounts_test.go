package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

func mountsReply(cleaned *bool) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			*cleaned = true
			writeJSON(w, http.StatusOK, apitypes.MountCleanJSON{Removed: []apitypes.LeftoverJSON{{Kind: "mount point", Agent: "old", Path: "/work/old/data"}}})
			return
		}
		writeJSON(w, http.StatusOK, apitypes.MountsJSON{
			Mounts:    []apitypes.HeldMountJSON{{Agent: "a", Tags: []string{"docs"}, Folder: "/srv/docs", At: "docs", Mode: "ro"}},
			Pending:   []apitypes.PendingMountJSON{{Agent: "a", Message: "Tag docs was removed. a keeps /srv/docs at docs until its next restart."}},
			Leftovers: []apitypes.LeftoverJSON{{Kind: "mount point", Agent: "old", Path: "/work/old/data"}},
		})
	}
}

func TestMountsListShowsMountsPendingChangesAndLeftovers(t *testing.T) {
	var cleaned bool
	s := newStubNode(t, mountsReply(&cleaned))
	var out bytes.Buffer
	require.NoError(t, MountsListCmd{NodeFlags: s.flags(t), Agent: "a"}.run(&out))
	assert.Equal(t, "GET /v1/mounts?agent=a", s.path)
	assert.Equal(t, "AGENT\tTAGS\tFOLDER\tAT\tMODE\na\tdocs\t/srv/docs\tdocs\tro\n"+
		"\npending, applied at each agent's next restart:\n  Tag docs was removed. a keeps /srv/docs at docs until its next restart.\n"+
		"\nleftovers no live agent owns (pao mounts clean removes them):\n  mount point of old: /work/old/data\n", out.String())
}

func TestMountsCleanAsksFirstUnlessYes(t *testing.T) {
	var cleaned bool
	s := newStubNode(t, mountsReply(&cleaned))
	var out bytes.Buffer
	require.NoError(t, MountsCleanCmd{NodeFlags: s.flags(t)}.run(strings.NewReader("n\n"), &out))
	assert.False(t, cleaned, "refused at the prompt")
	assert.Contains(t, out.String(), "this removes:\n  mount point of old: /work/old/data\nremove them? [y/N] nothing removed\n")

	out.Reset()
	require.NoError(t, MountsCleanCmd{NodeFlags: s.flags(t)}.run(strings.NewReader("y\n"), &out))
	assert.True(t, cleaned)
	assert.Contains(t, out.String(), "removed 1\n")
	var req apitypes.MountCleanRequestJSON
	require.NoError(t, json.Unmarshal([]byte(s.body), &req))
	assert.Equal(t, []apitypes.LeftoverJSON{{Kind: "mount point", Agent: "old", Path: "/work/old/data"}}, req.Leftovers, "the clean carries the leftovers shown")

	cleaned = false
	out.Reset()
	require.NoError(t, MountsCleanCmd{NodeFlags: s.flags(t), Yes: true}.run(strings.NewReader(""), &out))
	assert.True(t, cleaned, "--yes does not ask")
	assert.NotContains(t, out.String(), "[y/N]")
}

func TestMountsCleanWithNothingLeftSaysSo(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, apitypes.MountsJSON{})
	})
	var out bytes.Buffer
	require.NoError(t, MountsCleanCmd{NodeFlags: s.flags(t)}.run(strings.NewReader(""), &out))
	assert.Equal(t, "nothing to clean: every mount belongs to a live agent\n", out.String())
}
