package confine

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/shell"
)

// BridgeAddr is where, inside, the command reaches the proxy.
const BridgeAddr = "127.0.0.1:3128"

// Spec is what a confined command runs under.
type Spec struct {
	// Socket is the proxy's socket on the host; the bridge connects to it.
	Socket string `json:"socket"`
	// Mask lists host paths the command does not see: a directory shows
	// empty, a file shows as empty, and a path that does not exist stays
	// unseen even if the host makes it while the command runs.
	Mask []string `json:"mask"`
	// Home is a masked directory that receives a fresh disk-backed root
	// before any of the agent's allowed paths are restored.
	Home string `json:"home,omitempty"`
	// Tmp is a host directory mounted, writable, over /tmp, so the command
	// has a temp folder of its own that programs hard-coding /tmp use too
	// (#1153). Masked paths under /tmp are then left out: nothing of the
	// host's /tmp shows. A kept, read-only or placed path under the host's
	// /tmp is put back from a handle held before the mount, at its own path
	// in the new /tmp; the empty folder or file it is mounted on is made in
	// Tmp and stays there after the command ends, so Tmp should be a folder
	// removed with the agent. /tmp takes Tmp's own mode, so a 0700 folder
	// gives a /tmp only its owner can use, not the host's sticky 1777 one.
	// Empty leaves /tmp as the host's.
	Tmp string `json:"tmp,omitempty"`
	// ShmSize, when set, is the size in bytes of a private tmpfs mounted
	// over /dev/shm, so shared memory the command makes is its own, capped,
	// and gone with it (#1153). Zero leaves /dev/shm as the host's.
	ShmSize int64 `json:"shm_size,omitempty"`
	// Keep lists paths that stay visible even inside a masked directory, such
	// as the sockets of pao's own surfaces and the agent's own working
	// directory. A missing path is left alone.
	Keep []string `json:"keep,omitempty"`
	// ReadOnly lists paths that stay visible, as Keep does, but cannot be
	// written: the command can neither change what is there nor put
	// anything new in a directory. A missing path is left alone.
	ReadOnly []string `json:"read_only,omitempty"`
	// Hide lists paths hidden as Mask hides them, but after Keep, ReadOnly
	// and Places are put back, so one inside a kept directory stays hidden: a
	// folder of the user's that the agent's backend would load from, in a home
	// directory it otherwise keeps (ADR-0117 point 2). A path that does not
	// exist is left alone; nothing is shadowed for it.
	Hide []string `json:"hide,omitempty"`
	// Places put a host path at another path inside, read-only unless the
	// place is written to: what pao made for the command where the command
	// looks for it, such as its ssh directory in a home it otherwise does not
	// see, and a tag's folder inside an agent's home (ADR-0121 point 5).
	Places []Place `json:"places,omitempty"`
	// Policy supplies a read-only system policy directory at an absent
	// direct child of /etc. Its mount point exists only in this namespace.
	// The source is hidden. An existing target always blocks startup.
	Policy *Place `json:"policy,omitempty"`
	// Forwards are further loopback addresses, inside, carried to sockets on
	// the host: pao's own surfaces an agent reaches over TCP.
	Forwards []Forward `json:"forwards,omitempty"`
	// PidFile, when set, is where the host process writes the pid of the
	// namespaces' first process once it runs: pao enters its namespaces there
	// to change what the command sees while it runs (ADR-0112 point 6).
	PidFile string `json:"pid_file,omitempty"`
	// Command is the program and its arguments.
	Command []string `json:"command"`
}

// Place puts the host path From at At inside, read-only unless Write.
type Place struct {
	From  string `json:"from"`
	At    string `json:"at"`
	Write bool   `json:"write,omitempty"`
}

// ParsePlace reads a place written from=at, each an absolute path.
func ParsePlace(v string) (Place, error) {
	from, at, ok := strings.Cut(v, "=")
	if !ok || !strings.HasPrefix(from, "/") || !strings.HasPrefix(at, "/") {
		return Place{}, fmt.Errorf("place %q is not from=at, each an absolute path", v)
	}
	return Place{From: from, At: at}, nil
}

// Forward carries a loopback address inside to a socket on the host.
type Forward struct {
	Addr   string `json:"addr"`
	Socket string `json:"socket"`
}

// PaneCommand is the shell command that runs inner, a shell command line,
// confined under s through self's egress-exec command. s.Command is ignored:
// inner is run by sh.
func PaneCommand(self string, s Spec, inner string) string {
	var b strings.Builder
	b.WriteString("exec " + shell.Quote(self) + " egress-exec --socket " + shell.Quote(s.Socket))
	if s.Home != "" {
		b.WriteString(" --private-home " + shell.Quote(s.Home))
	}
	if s.Tmp != "" {
		b.WriteString(" --tmp " + shell.Quote(s.Tmp))
	}
	if s.ShmSize > 0 {
		b.WriteString(" --shm-size " + strconv.FormatInt(s.ShmSize, 10))
	}
	for _, m := range s.Mask {
		b.WriteString(" --mask " + shell.Quote(m))
	}
	for _, k := range s.Keep {
		b.WriteString(" --keep " + shell.Quote(k))
	}
	for _, r := range s.ReadOnly {
		b.WriteString(" --read-only " + shell.Quote(r))
	}
	for _, h := range s.Hide {
		b.WriteString(" --hide " + shell.Quote(h))
	}
	for _, pl := range s.Places {
		flag := " --place "
		if pl.Write {
			flag = " --place-rw "
		}
		b.WriteString(flag + shell.Quote(pl.From+"="+pl.At))
	}
	if s.Policy != nil {
		b.WriteString(" --policy " + shell.Quote(s.Policy.From+"="+s.Policy.At))
	}
	for _, f := range s.Forwards {
		b.WriteString(" --forward " + shell.Quote(f.Addr+"="+f.Socket))
	}
	if s.PidFile != "" {
		b.WriteString(" --pid-file " + shell.Quote(s.PidFile))
	}
	b.WriteString(" -- sh -c " + shell.Quote(inner))
	return b.String()
}

// ParseForward reads a forward written addr=socket.
func ParseForward(v string) (Forward, error) {
	addr, sock, ok := strings.Cut(v, "=")
	if !ok || addr == "" || sock == "" {
		return Forward{}, fmt.Errorf("forward %q is not addr=socket", v)
	}
	return Forward{Addr: addr, Socket: sock}, nil
}
