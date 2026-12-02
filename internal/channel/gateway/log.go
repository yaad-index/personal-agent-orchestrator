package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// libraryLog is the client library's logger. The library logs what it sends and
// receives, message text included, and the addresses it reaches; none of that
// belongs in pao's log. Only its warnings and errors are passed on, under the
// provider's name, with the attributes that say what went wrong and nothing that
// carries a message, a request or an address. The credential is masked in
// whatever is passed on.
type libraryLog struct {
	provider string
	token    string
	attrs    []slog.Attr
}

// keptAttrs are the library's attributes that are passed on.
var keptAttrs = map[string]bool{
	"err": true, "code": true, "error": true, "reconnect": true, "try": true,
	"delay": true, "retry_after": true, "can_resume": true, "last_heartbeat_ago": true,
}

func (l *libraryLog) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn
}

func (l *libraryLog) Handle(ctx context.Context, r slog.Record) error {
	args := []any{"provider", l.provider}
	keep := func(a slog.Attr) bool {
		if keptAttrs[a.Key] {
			args = append(args, a.Key, l.mask(fmt.Sprint(a.Value.Any())))
		}
		return true
	}
	for _, a := range l.attrs {
		keep(a)
	}
	r.Attrs(keep)
	slog.Default().Log(ctx, r.Level, "channel library: "+l.mask(r.Message), args...)
	return nil
}

func (l *libraryLog) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &libraryLog{provider: l.provider, token: l.token, attrs: append(append([]slog.Attr(nil), l.attrs...), attrs...)}
}

// WithGroup drops the group: the attributes kept are read by name alone.
func (l *libraryLog) WithGroup(string) slog.Handler { return l }

func (l *libraryLog) mask(s string) string {
	if l.token == "" {
		return s
	}
	return strings.ReplaceAll(s, l.token, "***")
}
