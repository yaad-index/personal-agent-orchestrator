package codex

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProcessStat(t *testing.T) {
	stat := "42 (name with ) and\n() S 17 " + strings.Repeat("0 ", 17) + "8754 0"
	parent, start, ok := processStat(stat, 42)
	require.True(t, ok)
	require.Equal(t, 17, parent)
	require.Equal(t, uint64(8754), start)
	for _, bad := range []string{"", "42 (x) S 17", "1" + stat, strings.Replace(stat, " S ", " Z ", 1), strings.Replace(stat, " 17 ", " -1 ", 1), strings.Replace(stat, "8754", "bad", 1)} {
		_, _, ok := processStat(bad, 42)
		require.False(t, ok)
	}
}

// A listener owned by the same user with a valid gate response is
// insufficient. The test binary is not the expected worker executable.
func TestWorkerPeerRejectsUnrelatedListener(t *testing.T) {
	g, _ := inspectionFixture(t, func() {})
	require.True(t, g.verify(t.Context(), "/work"))
	g.bound = nil
	pidFile := filepath.Join(t.TempDir(), "ns.pid")
	require.NoError(t, os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0600))
	native, err := os.Stat("/bin/sh")
	require.NoError(t, err)
	pao, err := os.Stat("/proc/self/exe")
	require.NoError(t, err)
	owner := &writerPeer{workerPeer: workerPeer{pidFile: pidFile, native: native, pao: pao}}
	g.checkPeer = owner.workerPeer.accepts
	require.False(t, g.verify(t.Context(), "/work"))
	g.checkPeer = owner.accepts
	require.False(t, g.verify(t.Context(), "/work"))
	require.Zero(t, owner.bound)
	require.Nil(t, g.bound)
}

// A process ID is meaningful only on a live local socket. A connection
// without host peer credentials must never identify the launcher.
func TestLocalPeerPID(t *testing.T) {
	_, path := inspectionFixture(t, func() {})
	conn, err := net.Dial("unix", path)
	require.NoError(t, err)
	require.Equal(t, os.Getpid(), localPeerPID(conn))
	require.NoError(t, conn.Close())
	require.Zero(t, localPeerPID(conn))
	left, right := net.Pipe()
	defer func() { _ = left.Close(); _ = right.Close() }()
	require.Zero(t, localPeerPID(left))
}
