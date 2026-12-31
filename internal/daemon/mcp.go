package daemon

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

// mcpOps is the node's operations as the MCP server sees them: the registry
// and the profiles, read as they are when a tool is called.
//
// Spawning, killing and reading harvests go to the same Manager and harvest
// store as the operator HTTP surface, as the subject the connection resolved
// to, so the access seam and the approval gate decide here exactly as there.
type mcpOps struct {
	reg        *registry.Registry
	thresholds func() registry.Thresholds
	profiles   func() (*launch.Set, error)
	mgr        *temp.Manager
	store      *harvest.Store
	layer      *comm.Layer
	auth       access.Authorizer
	// resolve finds the agents a target names, as routing does.
	resolve func(core.Target) ([]core.Profile, error)
}

func (o mcpOps) Agents() []mcpsrv.AgentInfo {
	now := time.Now()
	var out []mcpsrv.AgentInfo
	for _, a := range o.reg.All() {
		info := mcpsrv.AgentInfo{
			Name: a.Profile.Name, Tags: a.Profile.Tags, Backend: a.Profile.Backend, State: a.State.String(),
		}
		if info.Tags == nil {
			info.Tags = []string{}
		}
		info.Profile = a.Info.Profile
		info.Channel = a.Info.Channel
		info.Flag = string(a.Flag(now, thresholdsOf(o.thresholds)))
		out = append(out, info)
	}
	return out
}

func (o mcpOps) LaunchProfiles() ([]mcpsrv.LaunchProfileInfo, error) {
	set, err := o.profiles()
	if err != nil {
		return nil, err
	}
	var out []mcpsrv.LaunchProfileInfo
	for _, n := range set.Names() {
		r, _ := set.Get(n)
		out = append(out, mcpsrv.LaunchProfileInfo{Name: n, Description: r.Description})
	}
	return out, nil
}

func (o mcpOps) Spawn(ctx context.Context, who access.Subject, rec, name, channel string, tags []string, seed string) (string, error) {
	p, err := o.mgr.Spawn(ctx, temp.SpawnRequest{Profile: rec, Name: name, Channel: channel, Tags: tags, Seed: seed, Requester: who})
	return p.Name, err
}

func (o mcpOps) Kill(ctx context.Context, who access.Subject, name string) (mcpsrv.KillInfo, error) {
	res, err := o.mgr.Kill(ctx, temp.KillRequest{Name: name, Requester: who})
	if err != nil {
		return mcpsrv.KillInfo{}, err
	}
	m := res.Harvest
	summary := m.Summary()
	if res.WorkdirKept {
		summary += "\nthe workdir was kept: the harvest was incomplete"
	}
	return mcpsrv.KillInfo{
		HarvestID: m.ID, Complete: m.Complete, WorkdirKept: res.WorkdirKept,
		Files: len(m.Files), Bytes: m.Bytes, Summary: summary,
	}, nil
}

func harvestInfo(m harvest.Manifest, withFiles bool) mcpsrv.HarvestInfo {
	h := mcpsrv.HarvestInfo{
		ID: m.ID, Agent: m.Agent, Profile: m.Profile, Seed: m.Seed, Checkout: m.Checkout, Tags: m.Tags, Requester: m.Requester,
		Time: m.Time.Format(time.RFC3339), Complete: m.Complete, Bytes: m.Bytes,
	}
	if h.Tags == nil {
		h.Tags = []string{}
	}
	if withFiles {
		for _, f := range m.Files {
			h.Files = append(h.Files, mcpsrv.FileInfo{Path: f.Path, Size: f.Size})
		}
	}
	return h
}

func (o mcpOps) Harvests(who access.Subject) ([]mcpsrv.HarvestInfo, error) {
	ms, err := o.store.List(who)
	if err != nil {
		return nil, err
	}
	var out []mcpsrv.HarvestInfo
	for _, m := range ms {
		out = append(out, harvestInfo(m, false))
	}
	return out, nil
}

func (o mcpOps) Harvest(who access.Subject, id string) (mcpsrv.HarvestInfo, error) {
	m, err := o.store.Get(who, id)
	if err != nil {
		return mcpsrv.HarvestInfo{}, err
	}
	return harvestInfo(m, true), nil
}

func (o mcpOps) HarvestFile(who access.Subject, id, path string) ([]byte, error) {
	return o.store.Read(who, id, path)
}

// senderName is the name recipients read a message as coming from, and false
// for a subject that has none. It comes from the resolved subject and from
// nothing the caller supplies, so a caller cannot speak as another agent;
// pao's reserved names keep an agent from being called by the operator's. A
// subject that is neither the operator nor an agent is nobody and has no name.
func senderName(who access.Subject) (string, bool) {
	switch who.Kind {
	case access.KindOperator:
		return "operator", true
	case access.KindAgent:
		return who.Name, who.Name != ""
	default:
		return "", false
	}
}

// sentFormat is how a message sent through the MCP surface is written: an
// agent's words are Markdown, the operator's are plain (ADR-0050 point 2).
func sentFormat(who access.Subject) core.Format {
	if who.Kind == access.KindAgent {
		return core.FormatMarkdown
	}
	return core.FormatPlain
}

func (o mcpOps) Send(ctx context.Context, who access.Subject, byTag bool, target, text string, approve func() error) ([]mcpsrv.Delivered, error) {
	return o.Reply(ctx, who, byTag, target, text, "", approve)
}

func (o mcpOps) Reply(ctx context.Context, who access.Subject, byTag bool, target, text, quote string, approve func() error) ([]mcpsrv.Delivered, error) {
	var reply string
	if quote != "" {
		m, err := o.Message(who, "", quote)
		if err != nil {
			return nil, err
		}
		reply = m.ID
		text = "> " + strings.ReplaceAll(quote, "\n", "\n> ") + "\n" + text
	}
	sender, ok := senderName(who)
	if !ok {
		// Nobody sends nothing; to whoever it was it is the same as an agent
		// that is not there.
		return nil, route.NoMatch(core.Target{Kind: targetKind(byTag), Value: target})
	}
	kind := core.ByName
	if byTag {
		kind = core.ByTag
	}
	allow := func(p core.Profile) bool {
		return access.Allowed(o.auth, who, access.Route, access.AgentResource(p.Name, p.Tags))
	}
	// Who may be addressed is settled before the gate is asked, so a message to
	// no reachable agent is a not found and asks nobody.
	ps, err := o.resolve(core.Target{Kind: kind, Value: target})
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(ps, allow) {
		return nil, route.NoMatch(core.Target{Kind: kind, Value: target})
	}
	if err := approve(); err != nil {
		return nil, err
	}
	d, err := o.layer.Receive(ctx, comm.Inbound{
		Reply: reply, Source: "mcp", Sender: sender, Text: text, Kind: core.MessageContent, Format: sentFormat(who),
		Target: core.Target{Kind: kind, Value: target},
		// Routing is bounded by what the caller may address: an agent it may
		// not is left out, and when none is left the target matches nothing.
		Allow: allow,
	})
	if err != nil {
		return nil, err
	}
	var out []mcpsrv.Delivered
	for _, r := range d.Results {
		item := mcpsrv.Delivered{Agent: r.Agent, Launched: r.Launched}
		if r.Err != nil {
			item.Error = r.Err.Error()
		}
		out = append(out, item)
	}
	return out, nil
}

func targetKind(byTag bool) core.TargetKind {
	if byTag {
		return core.ByTag
	}
	return core.ByName
}

func (o mcpOps) Message(who access.Subject, id, quote string) (mcpsrv.MessageView, error) {
	var out mcpsrv.MessageView
	if who.Kind != access.KindAgent || who.Name == "" {
		return out, mcpsrv.ErrDenied
	}
	if (id == "") == (quote == "") {
		return out, errors.New("give exactly one of id and quote")
	}
	var m core.Message
	var err error
	if id != "" {
		m, err = o.layer.Fetch(who.Name, id)
	} else {
		m, err = o.layer.ResolveQuote(who.Name, quote)
	}
	if err != nil {
		return out, err
	}
	v, ok := o.reg.TempOf(who.Name)
	if !ok || m.Time.Before(v.Info.Created) {
		return out, errors.New("message not found")
	}
	out.ID, out.Sender, out.Text = m.ID, m.Sender, m.Text
	for _, r := range m.Reactions {
		out.Reactions = append(out.Reactions, r.By+" "+r.Emoji)
	}
	return out, nil
}

func (o mcpOps) React(ctx context.Context, who access.Subject, id, emoji string) error {
	if _, err := o.Message(who, id, ""); err != nil {
		return err
	}
	if emoji == "" || len(emoji) > 64 || strings.IndexFunc(emoji, func(r rune) bool { return r < 128 || unicode.IsSpace(r) }) >= 0 {
		return errors.New("expected a Unicode emoji")
	}
	return o.layer.ReactNative(ctx, who.Name, id, emoji)
}
