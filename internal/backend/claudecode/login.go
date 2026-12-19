package claudecode

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

// LoginEnv is the variable Claude Code reads a long-lived login token from.
// An agent given its login at pao's proxy holds a placeholder in it.
const LoginEnv = "CLAUDE_CODE_OAUTH_TOKEN"

// LoginLasts is how long a token from `claude setup-token` lasts.
const LoginLasts = 365 * 24 * time.Hour

// loginScrub are the variables that would outrank the login token, move the
// agent's model calls off the host it is filled in for, or put them on
// another backend's billing (ADR-0111 point 5).
var loginScrub = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX"}

var _ backend.LoginKeeper = Adapter{}

// LoginScrub implements backend.LoginKeeper.
func (Adapter) LoginScrub() []string { return append([]string(nil), loginScrub...) }

// CheckLogin implements backend.LoginKeeper. An agent given its login at
// pao's proxy sees the node user's ~/.claude and ~/.claude.json, so neither
// may hold another credential: no interactive login's file, which holds a
// live access token and the rotating refresh token every agent would refresh;
// no saved API key; and no key helper in the settings it may load (ADR-0111
// points 2 and 5).
func (Adapter) CheckLogin(home, workdir string) error {
	creds := filepath.Join(home, ".claude", ".credentials.json")
	if _, err := os.Lstat(creds); err == nil {
		return fmt.Errorf("%s holds an interactive login, which every agent here would see and refresh: remove it once the login token is in place", creds)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s cannot be checked: %w", creds, err)
	}
	state := filepath.Join(home, ".claude.json")
	if key, err := jsonHas(state, "primaryApiKey"); err != nil {
		return err
	} else if key {
		return fmt.Errorf("%s holds a saved API key, which would outrank the login token: remove it", state)
	}
	settings := []string{filepath.Join(home, ".claude", "settings.json")}
	if workdir != "" {
		settings = append(settings, filepath.Join(workdir, ".claude", "settings.json"), filepath.Join(workdir, ".claude", "settings.local.json"))
	}
	for _, f := range settings {
		if helper, err := jsonHas(f, "apiKeyHelper"); err != nil {
			return err
		} else if helper {
			return fmt.Errorf("%s sets apiKeyHelper, which would outrank the login token: remove it", f)
		}
	}
	return nil
}

// jsonHas reports whether the JSON object in file sets key to anything but
// null or an empty string. A file that is not there sets nothing; one that is
// not an object cannot be vouched for.
func jsonHas(file, key string) (bool, error) {
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s cannot be checked: %w", file, err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return false, fmt.Errorf("%s cannot be checked: it is not a JSON object", file)
	}
	v, ok := m[key]
	if !ok {
		return false, nil
	}
	switch string(v) {
	case "null", `""`:
		return false, nil
	}
	return true, nil
}
