package proxy

import (
	"bytes"
	"encoding/binary"
	"net"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// A client-supplied host name or even a verified host key cannot distinguish
// two ports using the same key. Match the client's session-bind proof to the
// server's actual key exchange on a live, tag-authorized CONNECT. Only the
// upstream half of that tunnel can register a proof.
type exchange struct {
	hostKey   string
	signature string
}

type observer struct {
	run    *run
	addr   string
	remote net.Addr
	buf    []byte
	banner bool
	done   bool
}

// Write observes the cleartext SSH identification and initial key exchange.
// Never delay or alter forwarding. Unknown framing simply earns no signing
// authority. Stop before encrypted traffic and bound pre-auth buffering.
func (o *observer) Write(p []byte) (int, error) {
	if !o.done {
		o.buf = append(o.buf, p...)
		o.consume()
		if o.done {
			o.buf = nil
		}
	}
	return len(p), nil
}

func (o *observer) consume() {
	for !o.banner {
		i := bytes.IndexByte(o.buf, '\n')
		if i < 0 {
			o.done = len(o.buf) > 8192
			return
		}
		o.banner = bytes.HasPrefix(o.buf[:i], []byte("SSH-2.0-"))
		o.buf = o.buf[i+1:]
	}
	for len(o.buf) >= 5 {
		n := binary.BigEndian.Uint32(o.buf)
		pad := int(o.buf[4])
		if n > 256*1024 || pad < 4 || int(n) < pad+2 {
			o.done = true
			return
		}
		end := int(n) + 4
		if len(o.buf) < end {
			return
		}
		payload := o.buf[5 : end-pad]
		o.buf = o.buf[end:]
		switch payload[0] {
		case 2, 4, 20: // IGNORE, DEBUG, KEXINIT
			continue
		case 31, 33: // Key exchange reply or group parameters
		default:
			o.done = true
			return
		}

		var reply struct{ HostKey, Ephemeral, Signature []byte }
		if ssh.Unmarshal(payload[1:], &reply) != nil {
			continue
		}
		o.done = true
		key, err := ssh.ParsePublicKey(reply.HostKey)
		if err != nil || o.run.verifyHost(o.addr, o.remote, key) != nil {
			return
		}
		o.run.mu.Lock()
		o.run.exchanges[o] = exchange{string(reply.HostKey), string(reply.Signature)}
		o.run.mu.Unlock()
		return
	}
}

func (o *observer) close() {
	o.run.mu.Lock()
	delete(o.run.exchanges, o)
	o.run.mu.Unlock()
}

// Each agent socket connection has its own binding. Forwarded or unbound
// clients list no identity and cannot use a node key. A bound one sees and
// signs with only the key its destination names (ADR-0163 point 4).
type boundAgent struct {
	signOnly
	run     *run
	session []byte
	proof   exchange
}

// key is the public half of the key the bound session's destination names,
// read from the agent's tags now; nil when it is bound to no live,
// tag-authorized tunnel.
func (a *boundAgent) key() ssh.PublicKey {
	a.run.mu.Lock()
	addr, found := "", false
	for o, e := range a.run.exchanges {
		if e == a.proof {
			addr, found = o.addr, true
			break
		}
	}
	a.run.mu.Unlock()
	if !found {
		return nil
	}
	// Tags may have been removed or changed since the tunnel was opened.
	name, ok := a.run.keyFor(addr)
	if !ok {
		return nil
	}
	pub, err := a.run.keyOf(name)
	if err != nil {
		return nil
	}
	return pub
}

func (a *boundAgent) live() bool { return a.key() != nil }

// List gives the one key the bound session's destination names, and none
// before a session-bind: a host is offered only its own key.
func (a *boundAgent) List() ([]*agent.Key, error) {
	if a.session == nil {
		return nil, nil
	}
	pub := a.key()
	if pub == nil {
		return nil, nil
	}
	keys, err := a.run.keyring.List()
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		if bytes.Equal(k.Marshal(), pub.Marshal()) {
			return []*agent.Key{k}, nil
		}
	}
	return nil, nil
}

func (a *boundAgent) Extension(name string, contents []byte) ([]byte, error) {
	if name != "session-bind@openssh.com" {
		return nil, agent.ErrExtensionUnsupported
	}
	var b struct {
		HostKey, Session, Signature []byte
		Forwarded                   bool
	}
	if a.session != nil || ssh.Unmarshal(contents, &b) != nil || b.Forwarded || len(b.Session) == 0 {
		return nil, errSignOnly
	}
	a.proof = exchange{string(b.HostKey), string(b.Signature)}
	if !a.live() {
		return nil, errSignOnly
	}
	key, err := ssh.ParsePublicKey(b.HostKey)
	var sig ssh.Signature
	if err != nil || ssh.Unmarshal(b.Signature, &sig) != nil || key.Verify(b.Session, &sig) != nil {
		return nil, errSignOnly
	}
	a.session = b.Session
	return []byte{6}, nil // SSH_AGENT_SUCCESS
}

func (a *boundAgent) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return a.SignWithFlags(key, data, 0)
}

func (a *boundAgent) SignWithFlags(key ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	// RFC 4252 section 7, with the optional OpenSSH host-bound method.
	var auth struct {
		Session               []byte
		Message               byte
		User, Service, Method string
		Signed                bool
		Algorithm             string
		Key                   []byte
		Rest                  []byte `ssh:"rest"`
	}
	if a.session == nil || ssh.Unmarshal(data, &auth) != nil || !bytes.Equal(auth.Session, a.session) ||
		auth.Message != 50 || auth.Service != "ssh-connection" || !auth.Signed || !bytes.Equal(auth.Key, key.Marshal()) {
		return nil, errSignOnly
	}
	// Only the key the destination names signs, as the tags say now.
	if bound := a.key(); bound == nil || !bytes.Equal(bound.Marshal(), key.Marshal()) {
		return nil, errSignOnly
	}
	switch auth.Method {
	case "publickey":
		if len(auth.Rest) != 0 {
			return nil, errSignOnly
		}
	case "publickey-hostbound-v00@openssh.com":
		var host struct{ Key string }
		if ssh.Unmarshal(auth.Rest, &host) != nil || host.Key != a.proof.hostKey {
			return nil, errSignOnly
		}
	default:
		return nil, errSignOnly
	}
	return a.run.keyring.SignWithFlags(key, data, flags)
}
