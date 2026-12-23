package codex

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// A managed writer must pass both the ordinary peer check and the
// account lease check on each connection. A reader never takes this lock.
type writerPeer struct {
	workerPeer
	lease writerLease
}

func (w *writerPeer) accepts(conn net.Conn) bool {
	return w.workerPeer.accepts(conn) && w.lease.heldBy(w.bound[0].pid)
}

// writerLease identifies the private directory locked by flock -F before
// native sign-in checks. Capture the host inode before starting the pane.
type writerLease struct {
	path string
	dir  os.FileInfo
}

// heldBy checks the lock on the server's own open file description.
// A competing process can make a lock busy, and a descriptor number can
// be reused between stat and fdinfo. Match the kernel's lock record too.
func (l writerLease) heldBy(pid int) bool {
	if pid <= 1 || l.dir == nil || !l.dir.IsDir() {
		return false
	}
	current, err := os.Lstat(l.path)
	if err != nil || !os.SameFile(current, l.dir) {
		return false
	}
	st, ok := current.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	key := fmt.Sprintf("%02x:%02x:%d", unix.Major(st.Dev), unix.Minor(st.Dev), st.Ino)
	proc := "/proc/" + strconv.Itoa(pid)
	files, err := os.ReadDir(proc + "/fd")
	if err != nil {
		return false
	}
	for _, f := range files {
		info, err := os.Stat(proc + "/fd/" + f.Name())
		if err != nil || !os.SameFile(info, l.dir) {
			continue
		}
		data, err := os.ReadFile(proc + "/fdinfo/" + f.Name())
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 9 && fields[0] == "lock:" && fields[2] == "FLOCK" && fields[3] == "ADVISORY" && fields[4] == "WRITE" &&
				fields[5] == strconv.Itoa(pid) && fields[6] == key && fields[7] == "0" && fields[8] == "EOF" {
				return true
			}
		}
	}
	return false
}
