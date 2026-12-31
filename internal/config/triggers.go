package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// TriggerFiles are the templates in the same snapshot as the rest of the node.
// The daemon decodes them with the trigger engine's validator.
func (s source) triggerFiles() (map[string][]byte, error) {
	dir := filepath.Join(s.root, "triggers")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var errs problems
	files := map[string][]byte{}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".yaml")
		if !ok || entry.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			errs.add(err)
			continue
		}
		files[name] = b
	}
	for path, b := range s.overlay {
		if filepath.Dir(path) != dir {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(path), ".yaml")
		if b == nil {
			delete(files, name)
		} else {
			files[name] = b
		}
	}
	if len(files) == 0 {
		files = nil
	}
	return files, errors.Join(errs...)
}

// ProposeTrigger checks a single template change against the live generation.
func (s *Store) ProposeTrigger(name string, b []byte) (*Proposal, error) {
	return s.ProposeTriggerMove(name, "", b)
}

// ProposeTriggerMove changes one template, optionally retiring its old name.
func (s *Store) ProposeTriggerMove(name, old string, b []byte) (*Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name == "" || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return nil, fmt.Errorf("invalid trigger name %q", name)
	}
	fp, err := s.fingerprint()
	if err != nil {
		return nil, err
	}
	before, err := s.ld.Load(s.path)
	if err != nil {
		return nil, err
	}
	if !Diff(s.live.Current(), before).Empty() {
		return nil, fmt.Errorf("configuration changed on disk, reload before editing triggers")
	}
	overlay := map[string][]byte{filepath.Join(filepath.Dir(s.path), "triggers", name+".yaml"): b}
	if old != "" {
		if _, ok := before.TriggerFiles[old]; !ok || before.TriggerFiles[name] != nil {
			return nil, fmt.Errorf("missing source or occupied trigger destination")
		}
		overlay[filepath.Join(filepath.Dir(s.path), "triggers", old+".yaml")] = nil
	}
	after, err := s.check(overlay)
	if err != nil {
		return nil, err
	}
	changes, err := s.describe(overlay)
	if err != nil {
		return nil, err
	}
	return &Proposal{Before: before, After: after, Changes: changes, overlay: overlay, fp: fp, store: s}, nil
}
