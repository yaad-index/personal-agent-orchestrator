package config

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
)

// Live holds the node's current configuration. A reload replaces it at one
// moment, and whoever reads it after that reads the new version (ADR-0120
// point 4); what was read before keeps the version it read.
type Live struct {
	cur atomic.Pointer[Config]
}

// NewLive holds cfg as the current configuration.
func NewLive(cfg *Config) *Live {
	l := &Live{}
	l.cur.Store(cfg)
	return l
}

// Current is the configuration in effect now.
func (l *Live) Current() *Config { return l.cur.Load() }

// Orchestrator is the node-level part of the configuration in effect now.
func (l *Live) Orchestrator() Orchestrator { return l.cur.Load().Orchestrator }

// Replace makes cfg the configuration in effect, if old still is. It reports
// whether it did: a reload that raced another keeps neither half.
func (l *Live) Replace(old, cfg *Config) bool { return l.cur.CompareAndSwap(old, cfg) }

// Reach says when a change to a setting takes effect.
type Reach int

const (
	// Reloadable settings are taken by a reload (ADR-0120 point 3).
	Reloadable Reach = iota + 1
	// RestartOnly settings are what the process is built around: a reload
	// whose difference touches one is refused.
	RestartOnly
)

// orchestratorReach is when a change to each of Orchestrator's settings takes
// effect, by field. Every field is here; a test holds it to that. A setting
// is restart-only when the process is built around it: it is read from the
// environment once, holds a live connection, or is made into something at
// start that nothing makes again. Each says why.
var orchestratorReach = map[string]Reach{
	"EgressLAN":        RestartOnly, // the egress plane's networks are made at start
	"Node":             RestartOnly, // names the local installation
	"Managed":          RestartOnly, // the file pao writes its managed settings to
	"AgentsDir":        RestartOnly, // withdrawn and refused at load (ADR-0146)
	"ProfilesDir":      RestartOnly, // the profile files the UI edits are opened at start
	"StateDir":         RestartOnly, // every store pao keeps is opened in it at start
	"Logs":             RestartOnly, // supervisor and daemon install their writers at startup
	"Metrics":          RestartOnly, // the metrics token is read at start
	"Owner":            RestartOnly, // the owner's identity record is made at start
	"Listen":           RestartOnly, // the listening socket the MCP sessions are on
	"UI":               RestartOnly, // session lifetime is set when the store is created
	"TokenEnv":         RestartOnly, // read from the environment once, then taken out of it
	"TmuxSocket":       RestartOnly, // the server the running agents' sessions are on
	"MessageWindow":    RestartOnly, // the message store is opened with it
	"NoticeQuietHours": RestartOnly, // the chat layer parses the window at startup
	"NoticePerMinute":  RestartOnly, // the chat layer sets its limit at startup
	"Level":            Reloadable,
	"MessagePrefix":    RestartOnly, // the control plane is made with it
	"NotifyLabel":      Reloadable,
	"UnattendedTags":   Reloadable,
	"Hosts":            Reloadable,
	"SSH":              RestartOnly, // its key is resolved once, at start
	"Tags":             Reloadable,
	"Skills":           Reloadable,
	"Gate":             Reloadable,
	"Temp":             Reloadable,
	"ProfileDefaults":  Reloadable,
	"Providers":        RestartOnly, // each holds a live connection, opened at start
	"Channels":         Reloadable,
	"MCPBindable":      RestartOnly, // reserves secrets and daemon variables before agents start
	"MCPUpstreams":     RestartOnly, // each holds a live connection, its credential read from the environment once
	"Bindings":         RestartOnly, // applied to the channels once, at start
	"Accounts":         RestartOnly, // the budget book and its readers are made at start
	"Budget":           RestartOnly, // the budget book polls on the schedule it starts with
	"SelfUpdate":       RestartOnly, // the self-update looks on the schedule it starts with
	"Priorities":       Reloadable,
	"Secrets":          RestartOnly, // read from the environment once, then taken out of it
	"Speech":           RestartOnly, // the inbox's speech client is made at start
	"InboxDays":        RestartOnly, // the inbox sweep runs on the schedule it starts with
	"InboxMaxMB":       RestartOnly, // the inbox is made with it
	"UIUploadMaxMB":    RestartOnly, // The upload handler captures the limit at startup.
	"OutboundFiles":    RestartOnly, // given to the channel layer once, at start
	"AutoRestart":      Reloadable,
	"Tasks":            RestartOnly, // the dispatcher is given the silence threshold once, at start
}

// derived are the fields read from no setting of their own but made from
// another's, named here: a difference in them is that setting's difference.
var derived = map[string]string{
	"managedChannels": "Channels",
}

// Difference is what a new configuration changes from the one in effect, by
// the names the configuration file gives each setting.
type Difference struct {
	// Reloadable are the changed settings a reload takes.
	Reloadable []string
	// RestartOnly are the changed settings only a restart takes.
	RestartOnly []string
}

// Empty reports whether nothing changed.
func (d Difference) Empty() bool { return len(d.Reloadable) == 0 && len(d.RestartOnly) == 0 }

// Diff is what next changes from cur.
func Diff(cur, next *Config) Difference {
	var d Difference
	add := func(name string, r Reach) {
		if r == Reloadable {
			d.Reloadable = append(d.Reloadable, name)
			return
		}
		d.RestartOnly = append(d.RestartOnly, name)
	}
	if !reflect.DeepEqual(cur.TriggerFiles, next.TriggerFiles) {
		add("triggers", Reloadable)
	}
	a, b := reflect.ValueOf(cur.Orchestrator), reflect.ValueOf(next.Orchestrator)
	t := a.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue // derived from a setting compared in its own right
		}
		if reflect.DeepEqual(a.Field(i).Interface(), b.Field(i).Interface()) {
			continue
		}
		// a setting nobody classed is taken as the process's own
		add(settingName(f), orchestratorReach[f.Name])
	}
	if derivedDiffer(cur.Orchestrator, next.Orchestrator) {
		// a derived field differs: what it is made from changed, whatever
		// else did
		for _, from := range slices.Sorted(maps.Values(derived)) {
			f, _ := t.FieldByName(from)
			if name := settingName(f); !slices.Contains(d.Reloadable, name) && !slices.Contains(d.RestartOnly, name) {
				add(name, orchestratorReach[from])
			}
		}
	}
	// the three files that move per person, and the grants, are taken by a
	// reload; the node's own bindings stay restart-only (ADR-0120 point 3)
	if !reflect.DeepEqual(cur.People, next.People) {
		add("people", Reloadable)
	}
	if !reflect.DeepEqual(cur.Access, next.Access) {
		add("access", Reloadable)
	}
	slices.Sort(d.Reloadable)
	slices.Sort(d.RestartOnly)
	return d
}

// derivedDiffer reports whether a and b differ in a field made from another:
// it compares them with every setting of b's made a's.
func derivedDiffer(a, b Orchestrator) bool {
	av, bv := reflect.ValueOf(a), reflect.ValueOf(&b).Elem()
	for i := range bv.NumField() {
		if bv.Type().Field(i).IsExported() {
			bv.Field(i).Set(av.Field(i))
		}
	}
	return !reflect.DeepEqual(a, b)
}

// settingName is the name the configuration file gives a field.
func settingName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
	if name == "" || name == "-" {
		return f.Name
	}
	return name
}
