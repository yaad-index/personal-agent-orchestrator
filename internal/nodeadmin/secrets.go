package nodeadmin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// The acts on secret entries (ADR-0137 point 6). An entry is written through
// Write; KindCheckSecret checks the value the operator set for one.
const (
	KindCreateSecret = "create_secret"
	KindEditSecret   = "edit_secret"
	KindRemoveSecret = "remove_secret"
	KindCheckSecret  = "check_secret"
)

// ErrNoSecretCheck is a check on a node that cannot make one.
var ErrNoSecretCheck = errors.New("this node cannot check secrets")

// Probe is a test request for a secret through the egress proxy: the status
// host answered a request carrying the secret's value, as the running node
// holds the secret, with whether a 401 refused only the form the value was
// sent in rather than the value. The value never leaves it.
type Probe func(ctx context.Context, secret, host string) (status int, formRefused bool, err error)

// SecretCheck is what a check of a secret entry found. It never holds the
// value, nor any part of it.
type SecretCheck struct {
	Name string `json:"name"`
	// Source says where the value is read from: the file or the variable.
	Source string `json:"source"`
	// OK says nothing is wrong.
	OK bool `json:"ok"`
	// Problems are what is wrong, each with what to do.
	Problems []string `json:"problems,omitempty"`
	// Hosts are the test requests made for an entry with inject hosts.
	Hosts []HostCheck `json:"hosts,omitempty"`
}

// HostCheck is one test request through the egress proxy.
type HostCheck struct {
	Host    string `json:"host"`
	Status  int    `json:"status,omitempty"`
	Refused bool   `json:"refused"`
	Note    string `json:"note,omitempty"`
}

// SecretFill says where the operator puts the value of the entry sec, which
// no agent sets (ADR-0137 point 6), resolved against the configuration at
// path.
func SecretFill(path string, sec config.Secret) string {
	if sec.Env != "" {
		return fmt.Sprintf("set the variable %s in pao's environment to the value of secret %s, alone, then restart the node: pao reads it once, at start", sec.Env, sec.Name)
	}
	file := sec.File
	if !filepath.IsAbs(file) {
		file = filepath.Join(filepath.Dir(path), file)
	}
	return fmt.Sprintf("write the value of secret %s to %s, alone, with no trailing newline, readable only by pao's user (mode 0600); then call %s", sec.Name, file, KindCheckSecret)
}

// FillSecret tells the operator where to put the value of the entry an
// allowed write of kind created or changed, and returns it for the agent. It
// is empty for a removal.
func (s *Service) FillSecret(ctx context.Context, who access.Subject, kind, name string) string {
	if kind == KindRemoveSecret || s.Store == nil {
		return ""
	}
	sec, err := s.Store.SavedSecret(name)
	if err != nil {
		return ""
	}
	fill := SecretFill(s.Store.Path(), sec)
	if s.Warn != nil {
		s.Warn(ctx, core.NoticeNodeChange, fmt.Sprintf("Secret %s was %s by %s. Its value is yours to set: %s.", name, map[string]string{KindCreateSecret: "created", KindEditSecret: "changed"}[kind], who.String(), fill))
	}
	return fill
}

// CheckSecret checks the value the operator set for the secret entry name, at
// the asking of who: that it can be read and is clean, and, for an entry with
// inject hosts, that each host does not refuse a request carrying it. It is
// an act at the gate at node-root, since it sends the value to those hosts.
// It reports what is wrong, never the value.
func (s *Service) CheckSecret(ctx context.Context, who access.Subject, name string) (SecretCheck, error) {
	if s.Store == nil {
		return SecretCheck{}, ErrNoSecretCheck
	}
	sec, err := s.Store.SavedSecret(name)
	if err != nil {
		return SecretCheck{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var hosts []string
	if sec.Inject != nil {
		hosts = sec.Inject.Hosts
	}
	detail := map[string]any{"name": name, "source": source(sec)}
	if len(hosts) > 0 {
		detail["test_hosts"] = strings.Join(hosts, ", ")
	}
	out, err := s.ActAt(ctx, who, KindCheckSecret, detail, false, config.NodeRoot)
	if err != nil {
		return SecretCheck{}, err
	}
	res := SecretCheck{Name: name, Source: source(sec)}
	readable := s.checkValue(sec, &res)
	stale := len(hosts) > 0 && s.Probe != nil && !s.taken(sec)
	if stale {
		// The proxy fills in the entry as the node took it at start: a test
		// request now could send the old value to a new host.
		res.Problems = append(res.Problems, fmt.Sprintf("the running node holds secret %s as it was at start, not as saved; restart_node, then check again", name))
	}
	for _, h := range hosts {
		hc := HostCheck{Host: h}
		switch {
		case !readable:
			hc.Note = "not tried: the value cannot be read"
		case s.Probe == nil:
			hc.Note = "not tried: this node has no egress proxy to send it through"
		case stale:
			hc.Note = "not tried: the node takes the saved entry at next restart"
		default:
			status, formRefused, err := s.Probe(ctx, name, h)
			switch {
			case err != nil:
				hc.Note = "not reached: " + err.Error()
				res.Problems = append(res.Problems, fmt.Sprintf("the test request to %s failed (%v); if the entry is new or changed, the node takes it at next restart: restart_node, then check again", h, err))
			case formRefused:
				hc.Status = status
				hc.Note = "the host refused the form the value was sent in (a Bearer token), not the value itself; the check cannot judge it"
			default:
				hc.Status = status
				hc.Refused = status == 401 || status == 403
				if hc.Refused {
					res.Problems = append(res.Problems, fmt.Sprintf("%s refused a request carrying the value (%d): it is wrong, expired or lacks the access needed", h, status))
				}
			}
		}
		res.Hosts = append(res.Hosts, hc)
	}
	res.OK = len(res.Problems) == 0
	var failure error
	if !res.OK {
		failure = errors.New(strings.Join(res.Problems, "; "))
	}
	s.Finish(ctx, who, out, failure)
	return res, nil
}

// taken reports whether the running node holds the secret entry sec as saved:
// the same source and the same inject hosts.
func (s *Service) taken(sec config.Secret) bool {
	if s.Running == nil {
		return false
	}
	run, ok := s.Running(sec.Name)
	if !ok || run.Env != sec.Env || run.File != sec.File || run.Confine != sec.Confine || (run.Inject == nil) != (sec.Inject == nil) {
		return false
	}
	return sec.Inject == nil || slices.Equal(run.Inject.Hosts, sec.Inject.Hosts)
}

func source(sec config.Secret) string {
	if sec.Env != "" {
		return "variable " + sec.Env
	}
	return "file " + sec.File
}

// checkValue checks the value can be read and is clean, adding what is wrong
// to res, and reports whether it could be read. The value is cleared once
// looked at.
func (s *Service) checkValue(sec config.Secret, res *SecretCheck) bool {
	var v []byte
	if sec.Env != "" {
		value, read := "", false
		if s.SecretEnv != nil {
			value, read = s.SecretEnv(sec.Name, sec.Env)
		}
		if !read {
			res.Problems = append(res.Problems, fmt.Sprintf("the node has not read %s yet: pao reads a secret's variable once, at start; set it, then restart the node", sec.Env))
			return false
		}
		v = []byte(value)
	} else {
		if dir := s.Store.SecretsDir(); config.InSecretsDir(filepath.Dir(dir), sec.File) {
			// A file named in the secrets directory must not lead out of it.
			real, err := filepath.EvalSymlinks(sec.File)
			realDir, derr := filepath.EvalSymlinks(dir)
			if err == nil && derr == nil && !config.InSecretsDir(filepath.Dir(realDir), real) {
				res.Problems = append(res.Problems, fmt.Sprintf("%s links out of the secrets directory; put the value in the file itself", sec.File))
				return false
			}
		}
		info, err := os.Stat(sec.File)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			res.Problems = append(res.Problems, fmt.Sprintf("%s does not exist; write the value there", sec.File))
			return false
		case err != nil:
			res.Problems = append(res.Problems, fmt.Sprintf("%s cannot be looked at: %v", sec.File, errors.Unwrap(err)))
			return false
		case !info.Mode().IsRegular():
			res.Problems = append(res.Problems, fmt.Sprintf("%s is not a regular file", sec.File))
			return false
		}
		if v, err = sec.ReadFile(); err != nil {
			res.Problems = append(res.Problems, fmt.Sprintf("%s is not readable by pao's user: %v", sec.File, errors.Unwrap(err)))
			return false
		}
	}
	defer clear(v)
	where := sec.File
	if sec.Env != "" {
		where = sec.Env
	}
	switch t := bytes.TrimSpace(v); {
	case len(v) == 0:
		res.Problems = append(res.Problems, fmt.Sprintf("%s is empty; put the value there", where))
		return false
	case len(t) == 0:
		res.Problems = append(res.Problems, fmt.Sprintf("%s holds only whitespace; put the value there", where))
		return false
	case len(t) != len(v):
		res.Problems = append(res.Problems, fmt.Sprintf("%s has whitespace or a newline before or after the value; remove it (printf '%%s' rather than echo)", where))
	}
	return true
}
