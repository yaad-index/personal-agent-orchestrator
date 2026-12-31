package main

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

func TestAccessGrantPostsTheGrantAndSaysWhatItGave(t *testing.T) {
	changed := true
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, apitypes.GrantChangeJSON{Changed: changed})
	})
	var out bytes.Buffer
	require.NoError(t, AccessGrantCmd{NodeFlags: s.flags(t), Subject: "agent:a", grantTarget: grantTarget{Tag: "team"}}.run(&out))
	assert.Equal(t, "POST /v1/access/grants", s.path)
	assert.JSONEq(t, `{"subject":"agent:a","kind":"agent","tag":"team"}`, s.body)
	assert.Equal(t, "agent:a may reach agents tagged team\n", out.String())

	changed = false
	out.Reset()
	require.NoError(t, AccessGrantCmd{NodeFlags: s.flags(t), Subject: "agent:a", grantTarget: grantTarget{Agent: "b"}}.run(&out))
	assert.Equal(t, "agent:a may reach agent b (already granted)\n", out.String())
}

func TestAccessRevokeDeletesByQuery(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, apitypes.GrantChangeJSON{Changed: false})
	})
	var out bytes.Buffer
	require.NoError(t, AccessRevokeCmd{NodeFlags: s.flags(t), Subject: "agent:a", grantTarget: grantTarget{Agent: "b"}}.run(&out))
	assert.Equal(t, "DELETE /v1/access/grants?kind=agent&name=b&subject=agent%3Aa", s.path)
	assert.Equal(t, "agent:a no longer reaches agent b (it was not granted)\n", out.String())
}

func TestAccessGrantsListsOneRowEach(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, apitypes.GrantsJSON{Version: 3, Grants: []apitypes.GrantJSON{
			{Subject: "agent:a", Kind: "agent", Tag: "team"}, {Subject: "agent:a", Kind: "agent", Name: "b"}}})
	})
	var out bytes.Buffer
	require.NoError(t, AccessGrantsCmd{NodeFlags: s.flags(t), Subject: "agent:a"}.run(&out))
	assert.Equal(t, "GET /v1/access/grants?subject=agent%3Aa", s.path)
	assert.Equal(t, "agent:a\tagents tagged team\nagent:a\tagent b\n", out.String())
}

func TestAGrantNeedsExactlyOneTarget(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, apitypes.GrantChangeJSON{Changed: true})
	})
	f := s.flags(t)
	defer func() { assert.Empty(t, s.path, "nothing was sent") }()
	assert.Error(t, AccessGrantCmd{NodeFlags: f, Subject: "agent:a"}.run(&bytes.Buffer{}))
	assert.Error(t, AccessRevokeCmd{NodeFlags: f, Subject: "agent:a", grantTarget: grantTarget{Agent: "b", Tag: "t"}}.run(&bytes.Buffer{}))
	assert.Error(t, AccessGrantCmd{NodeFlags: f, Subject: "agent:a", grantTarget: grantTarget{Tool: "x__y", Agent: "b"}}.run(&bytes.Buffer{}))
}

func TestAToolGrantIsOfKindTool(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, apitypes.GrantChangeJSON{Changed: true})
	})
	var out bytes.Buffer
	require.NoError(t, AccessGrantCmd{NodeFlags: s.flags(t), Subject: "agent:a", grantTarget: grantTarget{ToolTag: "research"}}.run(&out))
	assert.JSONEq(t, `{"subject":"agent:a","kind":"tool","tag":"research"}`, s.body)
	assert.Equal(t, "agent:a may reach tools tagged research\n", out.String())

	out.Reset()
	require.NoError(t, AccessRevokeCmd{NodeFlags: s.flags(t), Subject: "operator", grantTarget: grantTarget{Tool: "search__query"}}.run(&out))
	assert.Equal(t, "DELETE /v1/access/grants?kind=tool&name=search__query&subject=operator", s.path)
	assert.Equal(t, "operator no longer reaches tool search__query\n", out.String())
}
