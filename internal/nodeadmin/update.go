package nodeadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// KindUpdate is the kind of an update of the node's build an agent asks for:
// the gate judges it as pao.node_admin.update_node, its own act, apart from
// every configuration write and from a restart (ADR-0137 points 4 and 8).
const KindUpdate = "update_node"

// Latest is the target that names the newest published release. It is
// resolved to that release's tag before the gate, so the gate shows the
// version that would be installed.
const Latest = "latest"

// PendingUpdate is an update the gate allowed and the node was asked to
// install: who asked for it, the release, and what the gate was shown. It is
// kept on disk across the restart the update makes, so the node that comes
// back reports what came of it.
type PendingUpdate struct {
	// Agent is the agent that asked for the update.
	Agent string `json:"agent"`
	// Tag is the release to install.
	Tag string `json:"tag"`
	// Action is the name the gate judged the update by.
	Action string `json:"action"`
	// Answered says the operator answered the gate's question.
	Answered bool `json:"answered"`
	// Detail is what the gate was shown.
	Detail map[string]any `json:"detail"`
	// Ran says the install was carried out, its outcome in Failed.
	Ran bool `json:"ran,omitempty"`
	// Failed is why the install failed, empty when it succeeded.
	Failed string `json:"failed,omitempty"`
}

// Update asks the gate to update the node's build to the release named by
// target, a release tag or "latest", at the asking of who, and asks the node
// to install it once allowed (ADR-0137 point 4). Agents keep running across
// the restart the update makes (ADR-0051).
//
// It is its own act at the gate, pao.node_admin.update_node, shown the version
// to install beside the one running. It is guarded as a restart is: refused
// before the gate by the restart-loop guard and when the configuration on
// disk would not start the node, both checked again once allowed. Allowing it
// authorizes it; it is not done until the node that comes back reports it with
// ReportUpdate.
func (s *Service) Update(ctx context.Context, who access.Subject, target string) (Outcome, error) {
	if err := s.mayAsk(who, KindUpdate); err != nil {
		return Outcome{}, err
	}
	if s.UpdateNode == nil {
		return Outcome{}, fmt.Errorf("%w: this node cannot be updated from inside", ErrForbidden)
	}
	if s.Restarts == nil {
		return Outcome{}, fmt.Errorf("%w: this node keeps no restart-loop guard, so an agent cannot update it", ErrForbidden)
	}
	tag, err := s.resolve(ctx, target)
	if err != nil {
		return Outcome{}, err
	}
	if tag == s.Version {
		return Outcome{}, fmt.Errorf("%w: the node already runs %s", ErrInvalid, tag)
	}
	if err := s.Restarts.Check(); err != nil {
		return Outcome{}, err
	}
	if err := s.startable(); err != nil {
		return Outcome{}, err
	}
	detail := map[string]any{"version": tag, "running": orUnknown(s.Version)}
	if tag != strings.TrimSpace(target) {
		detail["asked_for"] = Latest
	}
	out, err := s.Act(ctx, who, KindUpdate, detail)
	if err != nil {
		return Outcome{}, err
	}
	if err := s.startable(); err != nil {
		s.Finish(ctx, who, out, err)
		return Outcome{}, err
	}
	if err := s.Restarts.Take(); err != nil {
		s.Finish(ctx, who, out, err)
		return Outcome{}, err
	}
	if err := s.UpdateNode(PendingUpdate{Agent: who.Name, Tag: tag, Action: out.Action, Answered: out.Answered, Detail: out.Detail}); err != nil {
		err = fmt.Errorf("the update could not be started: %w", err)
		s.Finish(ctx, who, out, err)
		return Outcome{}, err
	}
	return out, nil
}

// resolve names the release target asks for, refusing one this node could not
// install before anything is asked.
func (s *Service) resolve(ctx context.Context, target string) (string, error) {
	tag := strings.TrimSpace(target)
	if tag == "" {
		return "", fmt.Errorf("%w: name the release to install, or %q", ErrInvalid, Latest)
	}
	if tag == Latest {
		if s.LatestRelease == nil {
			return "", fmt.Errorf("%w: this node cannot look up the latest release; name it", ErrInvalid)
		}
		var err error
		if tag, err = s.LatestRelease(ctx); err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	if err := update.Check(tag); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return tag, nil
}

// ReportUpdate records what came of an update once the node is back, running
// the build it came back with: done only when the install ran without failing
// and the node now runs the release asked for, failed otherwise. The log and
// the operator are told as for any act; the returned error is the failure, nil
// when it was done.
func (s *Service) ReportUpdate(ctx context.Context, p PendingUpdate) error {
	var failure error
	switch {
	case !p.Ran:
		failure = errors.New("the node started again without installing the update")
	case p.Failed != "":
		failure = errors.New(p.Failed)
	case p.Tag != s.Version:
		failure = fmt.Errorf("the node came back running %s, not %s", orUnknown(s.Version), p.Tag)
	}
	out := Outcome{Tier: config.NodeAdmin, Action: p.Action, Answered: p.Answered, Detail: p.Detail}
	s.Finish(ctx, access.Agent(p.Agent), out, failure)
	return failure
}

func orUnknown(v string) string {
	if v == "" {
		return "unknown"
	}
	return v
}

// WriteUpdate keeps p at path durably: written to a temporary file, synced,
// and renamed over any earlier one.
func WriteUpdate(path string, p PendingUpdate) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	return err
}

// ReadUpdate reads the update kept at path; ok is false when there is none.
func ReadUpdate(path string) (p PendingUpdate, ok bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return PendingUpdate{}, false, nil
	}
	if err != nil {
		return PendingUpdate{}, false, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return PendingUpdate{}, false, fmt.Errorf("the pending update in %s is damaged: %w", path, err)
	}
	return p, true, nil
}
