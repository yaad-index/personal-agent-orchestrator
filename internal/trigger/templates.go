package trigger

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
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
	if _, err := access.ParseSubject(d.Owner); err != nil {
		return Trigger{}, err
	}
	t := Trigger{Name: name, Owner: d.Owner, Task: d.Task, Signal: d.Signal, Notify: d.Notify, Level: d.Level, State: Active}
	return t, t.Validate()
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

// runtimeState never supplies the definition. The schedule fingerprint lets
// a changed schedule start from its application time even across a restart.
type runtimeState struct {
	State      string    `json:"state"`
	Created    time.Time `json:"created"`
	Fired      time.Time `json:"fired,omitzero"`
	LastTask   string    `json:"last_task,omitempty"`
	Checked    time.Time `json:"checked,omitzero"`
	Log        []Entry   `json:"log,omitempty"`
	KeyHash    string    `json:"key_hash,omitempty"`
	Maker      string    `json:"maker,omitempty"`
	Unaccepted bool      `json:"unaccepted,omitempty"`
	Schedule   string    `json:"schedule_digest"`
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
	return statefile.Write(path, runtimeState{t.State, t.Created, t.Fired, t.LastTask, t.Checked, t.Log, t.KeyHash, t.Maker, t.Unaccepted, scheduleDigest(t.Signal)})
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
