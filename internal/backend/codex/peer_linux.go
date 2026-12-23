package codex

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// workerPeer pins the first verified process chain even if a later hook
// check fails. Create a fresh workerPeer for each new launch. The host
// writes pidFile outside the worker's writable mounts. Capture both executables
// before launching, never from paths reported by the socket.
type workerPeer struct {
	pidFile     string
	native, pao os.FileInfo
	bound       [3]processID
}

type processID struct {
	pid   int
	start uint64
}

func localPeerPID(conn net.Conn) int {
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		return 0
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return 0
	}
	var peer *unix.Ucred
	err = raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if e == nil {
			peer = cred
		}
	})
	if err != nil || peer == nil || int(peer.Uid) != os.Getuid() || peer.Pid <= 0 {
		return 0
	}
	return int(peer.Pid)
}

func (w *workerPeer) accepts(conn net.Conn) bool {
	pid := localPeerPID(conn)
	if pid == 0 {
		return false
	}
	data, err := os.ReadFile(w.pidFile)
	if err != nil {
		return false
	}
	initPID, err := strconv.Atoi(string(data))
	if err != nil || initPID <= 1 {
		return false
	}

	// The launch shell backgrounds the server then execs the native TUI.
	// The TUI remains the direct child of the namespace's PAO reaper.
	var chain [3]processID
	for i, exe := range [...]os.FileInfo{w.native, w.native, w.pao} {
		if i == 2 && pid != initPID {
			return false
		}
		base := "/proc/" + strconv.Itoa(pid)
		info, err := os.Stat(base + "/exe")
		if err != nil || exe == nil || !os.SameFile(info, exe) {
			return false
		}
		stat, err := os.ReadFile(base + "/stat")
		if err != nil {
			return false
		}
		parent, start, ok := processStat(string(stat), pid)
		if !ok {
			return false
		}
		chain[i] = processID{pid, start}
		pid = parent
	}
	if w.bound[0].pid != 0 && w.bound != chain {
		return false
	}
	w.bound = chain
	return true
}

// Linux stat field 2 (comm) can contain spaces, newlines and parentheses.
// Fields 4 and 22 give the parent and the start time in ticks since boot.
func processStat(stat string, pid int) (int, uint64, bool) {
	end := strings.LastIndexByte(stat, ')')
	if end < 0 || !strings.HasPrefix(stat, fmt.Sprintf("%d (", pid)) {
		return 0, 0, false
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 20 || fields[0] == "Z" || fields[0] == "X" {
		return 0, 0, false
	}
	parent, err := strconv.Atoi(fields[1])
	if err != nil || parent <= 0 {
		return 0, 0, false
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	return parent, start, err == nil && start != 0
}
