// Package runsecret gives an agent the secrets pao cannot put in at its
// egress, those that name no hosts, as files (ADR-0109 point 1): each value
// goes into a file only the node user can read, in a directory of the agent's
// own outside its working directory, while the agent carries one of the
// secret's tags. The agent is given each file's path in its environment at
// launch, whether the file is there or not, so a grant or a revocation needs
// no relaunch. The directory is made when the agent starts and removed when
// its session ends, and every leftover is swept when the node starts.
package runsecret

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// EnvPrefix begins the variable that names a secret's file.
const EnvPrefix = "PAO_SECRET_"

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// EnvName is the variable a secret's file path is given in: PAO_SECRET_ and the
// name in upper case, with '-' as '_'.
func EnvName(secret string) string {
	return EnvPrefix + strings.ToUpper(strings.ReplaceAll(secret, "-", "_"))
}

// Store keeps the run secrets under Dir, one directory per agent.
type Store struct {
	Dir string
	// Resolve returns a secret's value from where the orchestrator config says
	// it is held. Its error never carries the value.
	Resolve func(name string) ([]byte, error)
}

func (s *Store) agentDir(agent string) (string, error) {
	if !namePattern.MatchString(agent) {
		return "", fmt.Errorf("agent name %q", agent)
	}
	return filepath.Join(s.Dir, agent), nil
}

// Open makes agent's directory, empty, for a session about to start: what an
// earlier session of the same name left is removed.
func (s *Store) Open(agent string) error {
	dir, err := s.agentDir(agent)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(s.Dir, 0o700); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Mkdir(dir, 0o700)
}

// Sync makes agent's files the secrets in want, as their values are now: a
// file for each, written afresh where the value changed, and none for any
// other. An agent with no directory, one not running, is left alone. A secret
// that cannot be resolved has no file, and is reported, with the others still
// put in place.
func (s *Store) Sync(agent string, want []string) error {
	dir, err := s.agentDir(agent)
	if err != nil {
		return err
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil
	}
	var errs []error
	for _, secret := range want {
		if !namePattern.MatchString(secret) {
			errs = append(errs, fmt.Errorf("secret name %q", secret))
			continue
		}
		if err := s.put(dir, secret); err != nil {
			_ = os.Remove(filepath.Join(dir, secret))
			errs = append(errs, fmt.Errorf("secret %q for %s: %w", secret, agent, err))
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, e := range entries {
		if !slices.Contains(want, e.Name()) {
			errs = append(errs, os.RemoveAll(filepath.Join(dir, e.Name())))
		}
	}
	return errors.Join(errs...)
}

// put writes secret's value into dir, unless the file there already holds it.
func (s *Store) put(dir, secret string) error {
	value, err := s.Resolve(secret)
	if err == nil && len(value) == 0 {
		err = fmt.Errorf("secret %q is empty", secret)
	}
	if err != nil {
		return err
	}
	defer clear(value)
	path := filepath.Join(dir, secret)
	if have, err := os.ReadFile(path); err == nil {
		same := bytes.Equal(have, value)
		clear(have)
		if same {
			return nil
		}
	}
	f, err := os.CreateTemp(dir, "."+secret+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(value)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Path is where agent's secret is put for its run. It names a path only: the
// path is not the secret, and may be told to the agent.
func (s *Store) Path(agent, secret string) (string, error) {
	if !namePattern.MatchString(secret) {
		return "", fmt.Errorf("secret name %q", secret)
	}
	dir, err := s.agentDir(agent)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, secret), nil
}

// Env returns the variables naming where agent's file of each of secrets is,
// one per secret, whether the file is there now or not.
func (s *Store) Env(agent string, secrets []string) []string {
	var out []string
	for _, secret := range secrets {
		if p, err := s.Path(agent, secret); err == nil {
			out = append(out, EnvName(secret)+"="+p)
		}
	}
	sort.Strings(out)
	return out
}

// Agents are the agents with a directory: those whose session is under way.
func (s *Store) Agents() []string {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && namePattern.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

// Wipe removes agent's secrets. Having none is not an error.
func (s *Store) Wipe(agent string) error {
	dir, err := s.agentDir(agent)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Sweep removes every agent's secrets: at start no run is under way, so any
// left is from a run that ended without its wipe.
func (s *Store) Sweep() error {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, os.RemoveAll(filepath.Join(s.Dir, e.Name())))
	}
	return errors.Join(errs...)
}
