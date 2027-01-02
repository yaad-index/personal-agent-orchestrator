package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const loginSecret = "secrets:\n  - name: claude-login\n    env: PAO_CLAUDE_LOGIN\n"

func loginAccount(login string) string {
	return "accounts:\n  - name: sub\n    metered: true\n    reader: claude-subscription\n" + login
}

// An account's login names a node secret and the day its token was issued
// (ADR-0111); the secret is the account's alone, given to no task and no run.
func TestAnAccountsLoginIsLoadedAndItsSecretIsItsOwn(t *testing.T) {
	cfg, err := accountsConfig(t, loginSecret+loginAccount("    login:\n      secret: claude-login\n      deliver: direct\n      issued: 2026-12-19\n"), "account: sub\n")
	require.NoError(t, err)
	o := cfg.Orchestrator
	l, ok := o.AccountLogin("sub")
	require.True(t, ok)
	assert.Equal(t, AccountLogin{Secret: "claude-login", Deliver: LoginDirect, Issued: "2026-12-19"}, l)
	assert.True(t, o.BoundToAccount("claude-login"))
	assert.False(t, o.BoundToAccount(""))
	assert.False(t, o.BoundToAccount("other"))
	assert.False(t, o.ForAgents("claude-login"), "no task names it, and no run is given it")
	_, ok = o.AccountLogin("nope")
	assert.False(t, ok)
}

func TestAnAccountsLoginIsChecked(t *testing.T) {
	login := func(secret, issued string) string {
		return "    login:\n      secret: " + secret + "\n      deliver: proxy\n      issued: " + issued + "\n"
	}
	tomorrow := time.Now().AddDate(0, 0, 2).Format(LoginIssuedLayout)
	for name, c := range map[string]struct{ accounts, want string }{
		"unmetered": {loginSecret + "accounts:\n  - name: sub\n    metered: false\n" + login("claude-login", "2026-12-19"),
			"takes no login"},
		"no secret named":    {loginSecret + loginAccount(login(`""`, "2026-12-19")), "secret must name the node secret"},
		"no such secret":     {loginSecret + loginAccount(login("gone", "2026-12-19")), `secret "gone" is not a configured secret`},
		"secret injected":    {"secrets:\n  - name: claude-login\n    env: X\n    inject:\n      hosts: [api.anthropic.com]\n      env: T\n" + loginAccount(login("claude-login", "2026-12-19")), "sets its own inject"},
		"secret tagged":      {"secrets:\n  - name: claude-login\n    env: X\n    tags: [ops]\n" + loginAccount(login("claude-login", "2026-12-19")), "sets tags"},
		"no issue day":       {loginSecret + loginAccount("    login:\n      secret: claude-login\n      deliver: direct\n"), "issued must be the day"},
		"no delivery":        {loginSecret + loginAccount("    login:\n      secret: claude-login\n      issued: 2026-12-19\n"), "deliver must be direct"},
		"unknown delivery":   {loginSecret + loginAccount("    login:\n      secret: claude-login\n      deliver: env\n      issued: 2026-12-19\n"), "there is no default"},
		"not a day":          {loginSecret + loginAccount(login("claude-login", "19.12.2026")), "issued must be the day"},
		"issued in future":   {loginSecret + loginAccount(login("claude-login", tomorrow)), "is in the future"},
		"two accounts share": {loginSecret + loginAccount(login("claude-login", "2026-12-19")) + "  - name: two\n    metered: true\n    reader: claude-subscription\n" + login("claude-login", "2026-12-19"), `already account "sub"'s login`},
		"held by the ssh":    {loginSecret + "ssh:\n  keys: {lab: {secret: claude-login}}\n" + loginAccount(login("claude-login", "2026-12-19")), "already held by something else"},
	} {
		_, err := accountsConfig(t, c.accounts, "")
		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), c.want, name)
		}
	}
}
