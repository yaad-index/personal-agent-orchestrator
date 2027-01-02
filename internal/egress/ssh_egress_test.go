package egress

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// TestAnAgentCarryingATagReachesItsSSHLANHost pins issue #919 end to end
// through the plane: a node blocks its LAN, a tag's ssh: names a host on it,
// and an agent carrying the tag CONNECTs to that host through its egress with
// nothing else done. The node defines the key the tag names, as a node that
// loads must. It holds for a task's one-off, which is given no ssh of its own
// and so no signing, as it does for a configured agent. The hosts
// are read from the tags the agent carries at each CONNECT, as the daemon's
// plane reads them, so a tag gained while it runs opens the host.
func TestAnAgentCarryingATagReachesItsSSHLANHost(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = echo.Close() })
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); _ = c.Close() }()
		}
	}()

	node := config.Orchestrator{SSH: &config.SSHKeys{Keys: map[string]config.SSHKey{"lab": {Secret: "lab-key"}}}, Tags: map[string]config.Bundle{
		"lab":   {SSH: []config.SSHHost{{Host: "10.1.2.3", Key: "lab"}, {Host: "lan-box.example:2222", Key: "lab"}}},
		"other": {},
	}}
	var mu sync.Mutex
	carries := map[string][]string{"task-1": {"lab"}, "standing": {"lab"}, "plain": {"other"}}
	carried := func(agent string) []string {
		mu.Lock()
		defer mu.Unlock()
		return carries[agent]
	}

	e, _ := autoPlane(t)
	e.drv.LAN = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	e.drv.Carries = carried
	e.drv.SSHHosts = func(agent string) map[string]string { return node.SSHHosts(carried(agent)) }
	e.drv.LookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.1.2.4")}, nil
	}
	e.drv.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, echo.Addr().String())
	}

	require.NoError(t, e.Register("task-1"))
	for _, name := range []string{"task-1", "standing", "plain"} {
		_, _, err := e.wrap(core.Profile{Name: name, Workdir: t.TempDir(), Tags: carried(name)}, "claude", nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = e.Stop(name) })
	}
	sock := func(agent string) string { return filepath.Join(e.drv.Dir, agent, "proxy.sock") }

	for _, agent := range []string{"task-1", "standing"} {
		assert.Equal(t, http.StatusOK, tunnel(t, sock(agent), "10.1.2.3:22"), agent)
		assert.Equal(t, http.StatusOK, tunnel(t, sock(agent), "lan-box.example:2222"), agent)
		assert.Equal(t, http.StatusForbidden, tunnel(t, sock(agent), "10.1.2.3:2222"), agent+": a port the tag does not name")
		assert.Equal(t, http.StatusForbidden, tunnel(t, sock(agent), "10.9.9.9:22"), agent+": a host no tag names")
	}
	assert.Equal(t, http.StatusForbidden, tunnel(t, sock("plain"), "10.1.2.3:22"), "an agent not carrying the tag")

	// Adding the tag is the only thing done for the running agent.
	mu.Lock()
	carries["plain"] = []string{"other", "lab"}
	mu.Unlock()
	assert.Equal(t, http.StatusOK, tunnel(t, sock("plain"), "10.1.2.3:22"), "a tag gained while it runs")
}

// tunnel asks the proxy at sock for a tunnel to addr and reports its status;
// a tunnel opened is checked to carry bytes both ways.
func tunnel(t *testing.T, sock, addr string) int {
	t.Helper()
	c, err := net.Dial("unix", sock)
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	_, err = fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr)
	require.NoError(t, err)
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	require.NoError(t, err)
	if resp.StatusCode == http.StatusOK {
		_, err = io.WriteString(c, "SSH-2.0-x\r\n")
		require.NoError(t, err)
		line, err := br.ReadString('\n')
		require.NoError(t, err)
		assert.Equal(t, "SSH-2.0-x\r\n", line, "carried both ways")
	}
	return resp.StatusCode
}
