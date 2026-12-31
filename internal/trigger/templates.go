package trigger

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

type template struct {
	Name   string `yaml:"name"`
	Owner  string `yaml:"owner"`
	Signal Signal `yaml:"signal"`
	Task   Spec   `yaml:"task,omitempty"`
	Notify string `yaml:"notify,omitempty"`
	Level  string `yaml:"level,omitempty"`
}

func decodeTemplate(name string, b []byte) (Trigger, error) {
	var d template
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&d); err != nil {
		return Trigger{}, err
	}
	if dec.Decode(&yaml.Node{}) != io.EOF {
		return Trigger{}, errors.New("expected one YAML document")
	}
	if d.Name == "" {
		d.Name = name
	}
	if d.Name != name {
		return Trigger{}, errors.New("name must match filename")
	}
	if d.Owner == "" {
		d.Owner = access.Operator.String()
	}
	owner, err := access.ParseSubject(d.Owner)
	if err != nil {
		return Trigger{}, err
	}
	if owner.Kind == access.KindAgent {
		return Trigger{}, errors.New("template owner must be operator or a person")
	}
	t := Trigger{Name: name, Owner: d.Owner, Task: d.Task, Signal: d.Signal, Notify: d.Notify, Level: d.Level, State: Active}
	return t, t.validateDefinition()
}

// CheckTemplates validates the same snapshot used for firing.
func CheckTemplates(cfg *config.Config, known func(string) bool) error {
	for _, name := range slices.Sorted(maps.Keys(cfg.TriggerFiles)) {
		t, err := decodeTemplate(name, cfg.TriggerFiles[name])
		if err != nil {
			return fmt.Errorf("triggers/%s.yaml: %w", name, err)
		}
		if t.Notify == "" && !known(t.Task.Profile) {
			return fmt.Errorf("triggers/%s.yaml: unknown profile %q", name, t.Task.Profile)
		}
		for _, tag := range t.Task.Tags {
			if cfg.Orchestrator.TaskAdmin(tag) {
				return fmt.Errorf("triggers/%s.yaml: task-admin tag %q", name, tag)
			}
		}
		if tag, ok := cfg.Orchestrator.UndefinedTag(t.Task.Tags); ok {
			return fmt.Errorf("triggers/%s.yaml: undefined tag %q", name, tag)
		}
	}
	return nil
}

// TemplateNotes are what config check says of the configuration's triggers
// beside refusing them: a line for each whose task would start an agent that
// lacks a tag one of its tags requires (#613), so the spawn would be refused.
// Its agent carries the task's tags and its profile's tag.
func TemplateNotes(cfg *config.Config) []string {
	var notes []string
	for _, name := range slices.Sorted(maps.Keys(cfg.TriggerFiles)) {
		t, err := decodeTemplate(name, cfg.TriggerFiles[name])
		if err != nil || t.Notify != "" {
			continue
		}
		tags := slices.Clone(t.Task.Tags)
		if !slices.Contains(tags, t.Task.Profile) {
			tags = append(tags, t.Task.Profile)
		}
		if missing := cfg.Orchestrator.MissingRequired(tags); len(missing) > 0 {
			notes = append(notes, fmt.Sprintf("trigger %q (triggers/%s.yaml): its task's agent would be refused at spawn: %s", name, name, strings.Join(missing, ", ")))
		}
	}
	return notes
}

// runtimeState never supplies the definition. The schedule fingerprint lets
// a changed schedule start from its application time even across a restart.
type runtimeState struct {
	Authority    task.Authority `json:"authority,omitzero"`
	RootApproval string         `json:"root_approval,omitempty"`
	State        string         `json:"state"`
	Created      time.Time      `json:"created"`
	Fired        time.Time      `json:"fired,omitzero"`
	LastTask     string         `json:"last_task,omitempty"`
	Checked      time.Time      `json:"checked,omitzero"`
	Log          []Entry        `json:"log,omitempty"`
	KeyHash      string         `json:"key_hash,omitempty"`
	Maker        string         `json:"maker,omitempty"`
	Unaccepted   bool           `json:"unaccepted,omitempty"`
	Schedule     string         `json:"schedule_digest"`
}

func scheduleDigest(s Signal) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s.Every+"\x00"+s.Daily+"\x00"+s.Weekly)))
}

func (s *Store) configured(name, path string) (Trigger, error) {
	b, ok := s.Live.Current().TriggerFiles[name]
	if !ok {
		return Trigger{}, fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	t, err := decodeTemplate(name, b)
	if err != nil {
		return Trigger{}, err
	}
	var r runtimeState
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		t.Grantor = "operator"
		t.Created = time.Now()
		t.add(Entry{At: t.Created, Text: "loaded from configuration"})
		return t, s.save(path, t)
	}
	if err != nil {
		return Trigger{}, err
	}
	if err = json.Unmarshal(data, &r); err != nil {
		return Trigger{}, err
	}
	t.rootApproval = r.RootApproval
	if r.Authority.Grantor != "" {
		t.setAuthority(r.Authority)
	}
	t.State, t.Created, t.Fired, t.LastTask, t.Checked, t.Log, t.KeyHash, t.Maker, t.Unaccepted = r.State, r.Created, r.Fired, r.LastTask, r.Checked, r.Log, r.KeyHash, r.Maker, r.Unaccepted
	if r.Schedule != scheduleDigest(t.Signal) {
		if r.Schedule != "" {
			t.Checked = time.Now()
		}
		return t, s.save(path, t)
	}
	return t, nil
}

func (s *Store) save(path string, t Trigger) error {
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return err
	}
	return statefile.Write(path, runtimeState{t.authority(), t.rootApproval, t.State, t.Created, t.Fired, t.LastTask, t.Checked, t.Log, t.KeyHash, t.Maker, t.Unaccepted, scheduleDigest(t.Signal)})
}

// Reconcile starts new schedule clocks and retires only runtime records
// managed by configuration. Leave old whole files for manual conversion.
func (e *Engine) Reconcile() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.Store
	if s.Live == nil {
		return nil
	}
	if _, err := s.List(); err != nil {
		return err
	}
	files, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || s.Live.Current().TriggerFiles[name] != nil {
			continue
		}
		path := filepath.Join(s.Dir, f.Name())
		b, err := os.ReadFile(path)
		var r runtimeState
		if err == nil && json.Unmarshal(b, &r) == nil && r.Schedule != "" {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) edit(name string, t *Trigger, maker string) error {
	if e.Store.Live == nil {
		return nil
	}
	var b []byte
	var err error
	if t != nil {
		b, err = yaml.Marshal(template{name, t.Owner, t.Signal, t.Task, t.Notify, t.Level})
		if err != nil {
			return err
		}
	}
	p, err := e.NodeAdmin.Store.ProposeTrigger(name, b)
	if err != nil {
		return err
	}
	var res config.Result
	if maker != "" {
		who, err := access.ParseSubject(maker)
		if err != nil {
			return err
		}
		out, err := e.NodeAdmin.ApplyApproved(context.Background(), who, nodeadmin.Outcome{Action: ActionSetForOperator}, p)
		if err != nil {
			return err
		}
		res = out.Result
	} else {
		res, err = e.NodeAdmin.Store.Apply(p)
		if err != nil {
			return err
		}
	}
	if !res.Applied {
		return errors.New(res.Note)
	}
	return nil
}

func (e *Engine) triggerTier(ts ...Trigger) config.NodeTier {
	for _, t := range ts {
		if e.checkAgentTrigger(t) != nil {
			return config.NodeRoot
		}
	}
	return config.NodeAdmin
}

// ManageTriggers gates each verb independently. Reads never expose a key digest.
func (e *Engine) ManageTriggers(ctx context.Context, who access.Subject, op, name, to string) (result []Trigger, err error) {
	if e.NodeAdmin == nil || e.NodeAdmin.Tier(who) < config.NodeAdmin {
		return nil, ErrForbidden
	}
	read := op == "list" || op == "show"
	switch op {
	case "list", "show", "accept", "resume", "remove", "rename":
	default:
		return nil, ErrInvalid
	}
	if (op == "list") != (name == "") || (op == "rename") != (to != "") || (to != "" && !namePattern.MatchString(to)) {
		return nil, ErrInvalid
	}
	detail := map[string]any{"name": name, "new_name": to}
	tier := config.NodeAdmin
	var old Trigger
	if !read {
		var found bool
		old, found, err = e.read(name)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, ErrNotFound
		}
		tier = e.triggerTier(old)
		detail["template"] = old.definition()
		detail["state"] = old.State
	}
	out, err := e.NodeAdmin.ActAt(ctx, who, op+"_node_triggers", detail, read, tier)
	if err != nil {
		return nil, err
	}
	defer func() { e.NodeAdmin.Finish(ctx, who, out, err) }()
	e.mu.Lock()
	defer e.mu.Unlock()
	if op == "list" {
		all, err := e.Store.List()
		if err != nil {
			return nil, err
		}
		for i := range all {
			all[i].KeyHash = ""
		}
		return all, nil
	}
	t, err := e.Store.Get(name)
	if err != nil {
		return nil, err
	}
	if op == "show" {
		t.KeyHash = ""
		return []Trigger{t}, nil
	}
	if !sameDefinition(t, old) || t.State != old.State || e.triggerTier(t) > tier {
		return nil, ErrChanged
	}
	if op == "resume" || op == "accept" {
		if op == "accept" {
			if !out.Answered {
				return nil, fmt.Errorf("%w: acceptance requires an operator answer", ErrDenied)
			}
			if !old.Unaccepted {
				return nil, ErrInvalid
			}
			t, err = e.accept(name)
		} else {
			t, err = e.resume(name)
		}
		if err != nil {
			return nil, err
		}
		t.KeyHash = ""
		return []Trigger{t}, nil
	}
	if e.Store.Live == nil || e.NodeAdmin.Store == nil {
		return nil, ErrInvalid
	}
	var p *config.Proposal
	if op == "rename" {
		b, err := yaml.Marshal(template{to, t.Owner, t.Signal, t.Task, t.Notify, t.Level})
		if err != nil {
			return nil, err
		}
		p, err = e.NodeAdmin.Store.ProposeTriggerMove(to, name, b)
		if err != nil {
			return nil, err
		}
	} else {
		p, err = e.NodeAdmin.Store.ProposeTrigger(name, nil)
		if err != nil {
			return nil, err
		}
	}
	before, err := decodeTemplate(name, p.Before.TriggerFiles[name])
	if err != nil || !sameDefinition(before, t) {
		return nil, ErrChanged
	}
	applied, err := e.NodeAdmin.ApplyApproved(ctx, who, out, p)
	if err != nil {
		return nil, err
	}
	if !applied.Result.Applied {
		return nil, errors.New(applied.Result.Note)
	}
	if err = e.Store.Delete(name); err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if op == "rename" {
		fresh := Trigger{Grantor: t.Grantor, GrantorProfile: t.GrantorProfile, GrantorUser: t.GrantorUser, Name: to, Owner: t.Owner, Signal: t.Signal, Task: t.Task, Notify: t.Notify, Level: t.Level, State: t.State, Created: e.now(), Maker: who.String(), Unaccepted: t.Unaccepted || !out.Answered}
		if tier == config.NodeRoot {
			fresh.rootApproval = approvalDigest(fresh)
		}
		fresh.add(Entry{At: fresh.Created, Text: "renamed from " + name})
		if err = e.Store.Put(fresh); err != nil {
			return nil, err
		}
		return []Trigger{fresh}, nil
	}
	return []Trigger{}, nil
}

// Bind root authorization to this definition. A later tag promotion on an
// ordinary agent template must never inherit privileged firing rights.
func approvalDigest(t Trigger) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(describe(t)))) }
