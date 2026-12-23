package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// writerStamp ties an idle primary rollout to one verified launch. The
// record lives in private node state. It supplies no paths, commands or
// credentials to the next process. Reconstruct those from trusted inputs.
func (g *gateInspection) writerStamp(p core.Profile, w *writerPeer) string {
	if p.Name == "" || p.User == "" || g.rollout == "" || g.bound == nil {
		return ""
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || !threadID.MatchString(strings.TrimSpace(string(boot))) {
		return ""
	}
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "writer-v1 %s", boot)
	for _, s := range []string{
		ownerID(p), p.Account, p.Backend, p.Workdir, p.Transcript.Path, string(p.Mode),
		g.rollout, g.socket, g.account.user, g.account.workspace,
		g.config.server, g.config.url, g.config.binary, g.gate.command,
		w.lease.path, w.pidFile,
	} {
		_, _ = fmt.Fprintf(h, "%q\n", s)
	}
	_, _ = fmt.Fprintln(h, g.gate.timeout)
	for _, proc := range w.bound {
		if proc.pid <= 1 || proc.start == 0 {
			return ""
		}
		_, _ = fmt.Fprintln(h, proc.pid, proc.start)
	}
	for _, file := range []os.FileInfo{w.native, w.pao, w.lease.dir, g.bound} {
		if file == nil {
			return ""
		}
		stat, ok := file.Sys().(*syscall.Stat_t)
		if !ok {
			return ""
		}
		_, _ = fmt.Fprintln(h, stat.Dev, stat.Ino)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// rememberWriter only records a completed inspection after the follower
// has identified the primary thread. Never claim an existing session here.
func (g gateInspection) rememberWriter(ctx context.Context, p core.Profile, w *writerPeer, path string) bool {
	if g.bound == nil || g.rollout == "" || w.bound[0].pid == 0 {
		return false
	}
	rollout, err := (Reader{}).LocateTranscript(p.Transcript.Path)
	if err != nil || rollout != g.rollout {
		return false
	}
	g.checkPeer = w.accepts
	if !g.verify(ctx, p.Workdir) {
		return false
	}
	stamp := g.writerStamp(p, w)
	return stamp != "" && statefile.Write(path, stamp) == nil
}

// recheckWriter compares both ends of a live inspection against the
// checkpoint. A missing or stale checkpoint cannot enroll a new writer.
func (g *gateInspection) recheckWriter(ctx context.Context, p core.Profile, w *writerPeer, path string) bool {
	check, peer := *g, *w
	rollout, err := (Reader{}).LocateTranscript(p.Transcript.Path)
	if err != nil || (check.rollout != "" && check.rollout != rollout) {
		return false
	}
	check.rollout = rollout
	_, info := check.target()
	if info == nil {
		return false
	}
	check.bound = info
	check.checkPeer = func(c net.Conn) bool {
		if !peer.accepts(c) {
			return false
		}
		raw, err := readSetting(path)
		var want string
		return err == nil && json.Unmarshal(raw, &want) == nil && want != "" && want == check.writerStamp(p, &peer)
	}
	if !check.verify(ctx, p.Workdir) {
		return false
	}
	current, err := (Reader{}).LocateTranscript(p.Transcript.Path)
	if err != nil || current != rollout {
		return false
	}
	*w = peer
	check.checkPeer = w.accepts
	*g = check
	return true
}
