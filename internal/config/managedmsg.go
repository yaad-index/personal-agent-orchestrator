package config

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/defaultagent"
)

// ManagedMessage is the commit message for a write of the managed file from
// old to next (ADR-0055): a subject naming what changed, as
// "pao: routes.assignments v43: default for team dropped (was alice)", and a
// body saying who wrote it and why it is committed.
func ManagedMessage(old, next Managed) string {
	parts := describeManaged(old, next)
	if len(parts) == 0 {
		parts = []string{"managed file rewritten"}
	}
	return "pao: " + strings.Join(parts, "; ") + "\n\nWritten by pao to the file it manages (ADR-0055), and committed so the\nconfiguration folder stays clean for 'pao config sync' (ADR-0140)."
}

func describeManaged(old, next Managed) []string {
	var parts []string
	if d := describeAssignments(old.Routes.Assignments, next.Routes.Assignments); d != "" {
		parts = append(parts, d)
	}
	if !reflect.DeepEqual(old.Routes.Streams, next.Routes.Streams) {
		parts = append(parts, "routes.streams: "+describeKeys(deref(old.Routes.Streams), deref(next.Routes.Streams)))
	}
	if !reflect.DeepEqual(old.Routes.Bindings, next.Routes.Bindings) {
		n := 0
		if next.Routes.Bindings != nil {
			n = len(*next.Routes.Bindings)
		}
		parts = append(parts, fmt.Sprintf("routes.bindings: %d bindings", n))
	}
	if !reflect.DeepEqual(old.Channels, next.Channels) {
		byName := func(cs []Channel) map[string]Channel {
			m := map[string]Channel{}
			for _, c := range cs {
				m[c.Name] = c
			}
			return m
		}
		parts = append(parts, "channels: "+describeKeys(byName(old.Channels), byName(next.Channels)))
	}
	return parts
}

func deref[V any](m *map[string]V) map[string]V {
	if m == nil {
		return nil
	}
	return *m
}

// describeKeys names the keys added, removed and changed from a to b.
func describeKeys[V any](a, b map[string]V) string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(b)) {
		was, ok := a[k]
		switch {
		case !ok:
			out = append(out, k+" added")
		case !reflect.DeepEqual(was, b[k]):
			out = append(out, k+" changed")
		}
	}
	for _, k := range slices.Sorted(maps.Keys(a)) {
		if _, ok := b[k]; !ok {
			out = append(out, k+" removed")
		}
	}
	if len(out) == 0 {
		return "updated"
	}
	return strings.Join(out, ", ")
}

func describeAssignments(old, next *defaultagent.Document) string {
	if reflect.DeepEqual(old, next) {
		return ""
	}
	var a, b defaultagent.Document
	if old != nil {
		a = *old
	}
	if next != nil {
		b = *next
	}
	var out []string
	chans := map[string]bool{}
	for k := range a.Defaults {
		chans[k] = true
	}
	for k := range b.Defaults {
		chans[k] = true
	}
	for _, ch := range slices.Sorted(maps.Keys(chans)) {
		was, now := a.Defaults[ch], b.Defaults[ch]
		switch {
		case was == now:
		case now == "":
			out = append(out, fmt.Sprintf("default for %s dropped (was %s)", ch, was))
		case was == "":
			out = append(out, fmt.Sprintf("default for %s set to %s", ch, now))
		default:
			out = append(out, fmt.Sprintf("default for %s moved from %s to %s", ch, was, now))
		}
	}
	if !reflect.DeepEqual(a.Displaced, b.Displaced) {
		out = append(out, "holds: "+describeKeys(a.Displaced, b.Displaced))
	}
	if !reflect.DeepEqual(a.Mirrors, b.Mirrors) {
		out = append(out, "mirrors: "+describeKeys(a.Mirrors, b.Mirrors))
	}
	head := fmt.Sprintf("routes.assignments v%d", b.Version)
	if len(out) == 0 {
		return head
	}
	return head + ": " + strings.Join(out, ", ")
}
