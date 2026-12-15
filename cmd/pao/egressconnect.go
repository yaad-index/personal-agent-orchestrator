package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"

	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
)

// EgressConnectCmd carries ssh through a confined agent's proxy (ADR-0104
// point 5): it is the ProxyCommand of the ssh configuration pao gives the
// agent, and is not meant to be typed.
type EgressConnectCmd struct {
	Host string `arg:"" help:"The host to reach."`
	Port string `arg:"" help:"Its port."`
}

// Run implements egress-connect: it asks the proxy for a tunnel to the host
// and carries standard input and output through it.
func (c EgressConnectCmd) Run() error {
	addr := net.JoinHostPort(c.Host, c.Port)
	conn, err := net.Dial("tcp", confine.BridgeAddr)
	if err != nil {
		return fmt.Errorf("egress-connect: the proxy: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr); err != nil {
		return fmt.Errorf("egress-connect: %w", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return fmt.Errorf("egress-connect: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		why, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("egress-connect: %s: %s", addr, bytesTrim(why))
	}
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() { _, _ = io.Copy(os.Stdout, br); close(done) }()
	<-done
	return nil
}

func bytesTrim(b []byte) string {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return string(b)
}
