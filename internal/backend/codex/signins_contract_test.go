//go:build contract

package codex_test

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestSignInEvidence checks one owner's redacted subscription log offline.
// Never echo input, paths or parse errors that might contain sensitive data.
func TestSignInEvidence(t *testing.T) {
	path := os.Getenv("PAO_SIGNIN_EVIDENCE")
	if path == "" {
		t.Skip("no observation log supplied")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal("cannot open observation log")
	}
	defer func() { _ = f.Close() }()
	counts, err := checkSignIns(f, time.Now())
	t.Logf("required sign-ins including setup=%d explicit logouts=%d revocations=%d", counts.required, counts.logout, counts.revoked)
	require.NoError(t, err)
}

type signInCounts struct {
	required, logout, revoked int
}

func checkSignIns(r io.Reader, now time.Time) (signInCounts, error) {
	var counts signInCounts
	var start, previous, lastLogin, firstTurn, lastTurn time.Time
	const day = 24 * time.Hour
	lines := bufio.NewScanner(r)
	ended := false
	tooFrequent := false
	for lines.Scan() {
		stamp, event, ok := strings.Cut(lines.Text(), " ")
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if !ok || err != nil || at.IsZero() || at.After(now) || at.Before(previous) || ended {
			return counts, errors.New("invalid or out-of-order observation")
		}
		if start.IsZero() {
			if event != "setup" {
				return counts, errors.New("initial interactive setup is missing")
			}
			start = at
		}
		switch event {
		case "setup", "required":
			if event == "setup" && counts.required > 0 {
				return counts, errors.New("duplicate setup")
			}
			if !lastLogin.IsZero() && at.Sub(lastLogin) < 30*day {
				tooFrequent = true
			}
			lastLogin = at
			counts.required++
		case "logout":
			counts.logout++
		case "revoked":
			counts.revoked++
		case "normal":
			if firstTurn.IsZero() {
				firstTurn = at
			}
			lastTurn = at
		case "complete":
			ended = true
		default:
			return counts, errors.New("unexpected observation type")
		}
		previous = at
	}
	switch {
	case lines.Err() != nil:
		return counts, errors.New("unreadable observation log")
	case tooFrequent:
		return counts, errors.New("two required sign-ins within 30 days")
	case counts.logout+counts.revoked != 0:
		return counts, errors.New("interrupted observation requires separate review")
	case !ended || firstTurn.IsZero() || lastTurn.Sub(firstTurn) < 31*day || lastTurn.Before(lastLogin):
		return counts, errors.New("incomplete 31-day observation")
	}
	return counts, nil
}

func TestSignInWindows(t *testing.T) {
	const begin = "2026-01-01T00:00:00Z setup\n2026-01-01T00:00:00Z normal\n"
	const end = "2026-02-01T00:00:00Z normal\n2026-02-01T00:00:00Z complete\n"
	now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, log string
		want      int
	}{
		{"once", begin + end, 1},
		{"boundary", begin + "2026-01-31T00:00:00Z required\n" + end, 2},
		{"too soon", begin + "2026-01-30T23:59:59Z required\n" + end, 0},
		{"rolling", begin + "2026-01-31T00:00:00Z required\n2026-02-01T00:00:00Z required\n" + end, 0},
		{"same instant", begin + "2026-01-01T00:00:00Z required\n" + end, 0},
		{"short", begin + strings.ReplaceAll(end, "2026-02-01", "2026-01-31"), 0},
		{"future", begin + strings.ReplaceAll(end, "2026-02-01", "2027-01-31"), 0},
		{"unordered", begin + "2025-12-31T23:59:00Z normal\n" + end, 0},
		{"missing setup", end, 0},
		{"no turns", "2026-01-01T00:00:00Z setup\n2026-02-01T00:00:00Z complete\n", 0},
		{"truncated", begin, 0},
		{"extra", begin + end + end, 0},
		{"simulated", begin + "2026-01-02T00:00:00Z simulated\n" + end, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			counts, err := checkSignIns(strings.NewReader(tc.log), now)
			if tc.want == 0 {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, counts.required)
		})
	}
	counts, err := checkSignIns(strings.NewReader(begin+"2026-01-03T00:00:00Z revoked\n2026-01-04T00:00:00Z logout\n"+end), now)
	require.Error(t, err)
	require.Equal(t, signInCounts{required: 1, logout: 1, revoked: 1}, counts)
}
