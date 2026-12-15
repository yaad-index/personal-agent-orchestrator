package gate

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A shell line of plain calls that only read runs unasked, as a read does
// (ADR-0090 point 1).
func TestAShellLineThatOnlyReadsIsAllowedUnasked(t *testing.T) {
	asker := &fakeAsker{}
	g, _ := newGate(t, "", nil, asker)
	for _, line := range []string{"ls -la", "cd src && grep -rn foo . | sort | head", "find . -name '*.go' 2>/dev/null"} {
		d := g.Decide(context.Background(), bash(line))
		assert.True(t, d.Allow, line)
		assert.Equal(t, "rule", d.Via, line)
		assert.Equal(t, "it only reads", d.Reason, line)
	}
	assert.Empty(t, asker.asked())
}

// Anything more than a read is asked, as before, and its "always" remembers
// each command.
func TestALineThatDoesMoreThanReadIsAsked(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true}}
	g, _ := newGate(t, "", nil, asker)
	for _, line := range []string{"ls > out", "cat f && make", "sort -o f f", "find . -delete", "ssh h ls"} {
		d := g.Decide(context.Background(), bash(line))
		assert.Equal(t, "operator", d.Via, line)
	}
	assert.Len(t, asker.asked(), 5)
}

// Reads are let through only where reads are: a node whose gate asks about
// every read asks about these too.
func TestAShellReadIsAskedWhereReadsAreNotAllowed(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true}}
	g, _ := newGate(t, "", nil, asker)
	g.AutoAllow = map[Risk]bool{}
	d := g.Decide(context.Background(), bash("ls"))
	assert.Equal(t, "operator", d.Via)
	d = g.Decide(context.Background(), req(WebSearchTool, `{"query":"x"}`))
	assert.Equal(t, "operator", d.Via)
	assert.Len(t, asker.asked(), 2)
}

// A deny or an ask rule, and a task's refused standing, come before a read.
func TestARuleOrARefusedStandingComesBeforeARead(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true}}
	g, _ := newGate(t, `[
		{"tool":"Bash","match":"secrets","effect":"deny","source":"config"},
		{"tool":"Bash","match":"/etc","effect":"ask","source":"config"},
		{"tool":"WebFetch","effect":"ask","source":"config"}
	]`, nil, asker)
	d := g.Decide(context.Background(), bash("cat secrets.txt"))
	assert.False(t, d.Allow)
	assert.Equal(t, "rule", d.Via)
	d = g.Decide(context.Background(), bash("ls /etc"))
	assert.Equal(t, "operator", d.Via)
	d = g.Decide(context.Background(), req(WebFetchTool, `{"url":"https://93.184.215.14/"}`))
	assert.Equal(t, "operator", d.Via, "a node keeps fetches asked with an ask rule")
	assert.Len(t, asker.asked(), 2)

	g.Standing = &fakeStanding{c: Refused, why: "the task ended"}
	d = g.Decide(context.Background(), bash("ls"))
	assert.False(t, d.Allow)
	assert.Equal(t, "standing", d.Via)
}

func resolving(addrs ...string) func(context.Context, string) ([]netip.Addr, error) {
	return func(context.Context, string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, a := range addrs {
			out = append(out, netip.MustParseAddr(a))
		}
		return out, nil
	}
}

// A web search, and a fetch of the web, are reads (ADR-0090 point 3).
func TestAWebSearchAndAFetchOfTheWebAreAllowedUnasked(t *testing.T) {
	asker := &fakeAsker{}
	g, _ := newGate(t, "", nil, asker)
	g.Resolve = resolving("93.184.215.14", "2606:2800:21f:cb07:6820:80da:af6b:8b2c")
	for tool, in := range map[string]string{
		WebSearchTool: `{"query":"go generics"}`,
		WebFetchTool:  `{"url":"https://example.com/page","prompt":"summarise"}`,
	} {
		d := g.Decide(context.Background(), req(tool, in))
		assert.True(t, d.Allow, tool)
		assert.Equal(t, "rule", d.Via, tool)
	}
	assert.Empty(t, asker.asked())
}

// A fetch of this host or its network, or of a URL or host pao cannot place,
// is asked, with the reason beside it (ADR-0090 point 4).
func TestAFetchOfThisNetworkIsAsked(t *testing.T) {
	for name, c := range map[string]struct {
		url     string
		resolve func(context.Context, string) ([]netip.Addr, error)
		note    string
	}{
		"loopback":            {"http://127.0.0.1:8080/", nil, "on this host or its network (127.0.0.1)"},
		"localhost":           {"http://localhost/", resolving("127.0.0.1", "::1"), "on this host or its network"},
		"cloud metadata":      {"http://169.254.169.254/latest/meta-data/", nil, "(169.254.169.254)"},
		"a private network":   {"http://172.20.5.10/api", nil, "(172.20.5.10)"},
		"a name resolving in": {"https://home.lan/", resolving("10.0.0.5"), "home.lan is on this host or its network (10.0.0.5)"},
		"one address in":      {"https://mixed.example/", resolving("93.184.215.14", "172.16.0.1"), "(172.16.0.1)"},
		"an overlay network":  {"https://node.tail/", resolving("100.100.1.1"), "(100.100.1.1)"},
		"this network":        {"http://0.0.0.0:22/", nil, "(0.0.0.0)"},
		"ipv6 loopback":       {"http://[::1]/", nil, "(::1)"},
		"ipv6 unique local":   {"http://[fd00::1]/", nil, "(fd00::1)"},
		"ipv6 link-local":     {"http://[fe80::1]/", nil, "(fe80::1)"},
		"ipv4 mapped":         {"http://[::ffff:127.0.0.1]/", nil, "on this host or its network"},
		"a trailing dot":      {"http://localhost./", resolving("127.0.0.1"), "localhost is on this host"},
		"not http":            {"file:///etc/passwd", nil, "not of an http or https URL"},
		"another scheme":      {"ftp://example.com/x", resolving("93.184.215.14"), "not of an http or https URL"},
		"mapped overlay":      {"http://[::ffff:100.100.1.1]/", nil, "(::ffff:100.100.1.1)"},
		"0.x":                 {"http://0.1.2.3/", nil, "(0.1.2.3)"},
		"ipv6 unspecified":    {"http://[::]/", nil, "(::)"},
		"no host":             {"https:///x", nil, "not of an http or https URL"},
		"no URL":              {"", nil, "not of an http or https URL"},
		"a failed look-up":    {"https://nowhere.example/", func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("nxdomain") }, "could not be looked up"},
		"no address":          {"https://nowhere.example/", resolving(), "could not be looked up"},
	} {
		asker := &fakeAsker{ans: Answer{Allow: false}}
		g, _ := newGate(t, "", nil, asker)
		g.Resolve = c.resolve
		if g.Resolve == nil {
			g.Resolve = func(context.Context, string) ([]netip.Addr, error) {
				t.Errorf("%s: an address is not looked up", name)
				return nil, nil
			}
		}
		g.AskTimeout = 1
		d := g.Decide(context.Background(), req(WebFetchTool, `{"url":"`+c.url+`"}`))
		assert.False(t, d.Allow, name)
		assert.Len(t, asker.asked(), 1, name)

		// unanswered, the agent is told why it was not let through
		g.Asker = &fakeAsker{block: true}
		d = g.Decide(context.Background(), req(WebFetchTool, `{"url":"`+c.url+`"}`))
		assert.Equal(t, "closed", d.Via, name)
		assert.Contains(t, d.Reason, c.note, name)
	}
}

// The operator's "always" for a fetch of this network is remembered, and holds.
func TestARememberedFetchOfThisNetworkHolds(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true}}
	g, _ := newGate(t, "", nil, asker)
	in := `{"url":"http://172.20.5.10/api"}`
	assert.Equal(t, "operator", g.Decide(context.Background(), req(WebFetchTool, in)).Via)
	d := g.Decide(context.Background(), req(WebFetchTool, in))
	assert.True(t, d.Allow)
	assert.Equal(t, "rule", d.Via)
	assert.Len(t, asker.asked(), 1)
}
