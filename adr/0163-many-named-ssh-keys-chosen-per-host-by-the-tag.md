# ADR 0163: Many named ssh keys, chosen per host by the tag

**Status:** Implemented

**Builds on:** ADR-0104 (point 5, a tag's `ssh` hosts and the agent socket), ADR-0125 (the key signs only for a live session to a tag-authorized destination), ADR-0053 and ADR-0064 (a key is its own credential), ADR-0065 (tags). **Amends:** ADR-0104 point 5 (one node key becomes many named keys; a tag's ssh host names the key used there). **Supersedes:** nothing. **Relates to:** #1164.

## Context

ADR-0104 point 5 gives a node one key for its confined agents' own ssh, `ssh.key`, and a tag's `ssh: [host, ...]` only says where an agent may reach with it. An operator who wants a different key per host, one for a services box and another for a monitoring box, cannot say so: every agent with any `ssh` grant signs with the same key everywhere.

ADR-0125 already bounds the key at signing. The agent socket signs only on an agent connection whose OpenSSH session-bind proof matches the key exchange pao saw on a live, tag-authorized tunnel, so the socket knows, for each signing request, the exact `address:port` it is for (`internal/egress/proxy/binding.go`).

## Decision

1. **The node defines named keys, and `ssh.key` is gone.** `ssh.keys` maps a key name to `{secret: <name>}`. A key name is lowercase letters, digits, `-` or `_`, starting with a letter or digit. Each key's secret is configured, is not injected through the egress proxy, and is no other credential: not an exec host's key, not an upstream server's, a provider's, an account's or a speech service's. `ssh.known_hosts` is unchanged, one list for every key. There is no default key. A configuration that still has `ssh.key` is refused at load with a message that says what to write instead. There is no migration tool and no config upgrade step: the operator rewrites each tag by hand.

2. **A tag's ssh host names its key.** A tag's `ssh` is a list of `{host: <address[:port]>, key: <name>}`. The address is checked as today, `:port` 22 by default. A host written without a key, the old bare form included, is a config error that names the host and shows the new form.

3. **One host has one key across the node.** Two tags may name the same key for different hosts, or for the same host. Two entries naming different keys for the same `address:port`, in one tag or in two, are a config error. So is a key the node does not define. The check is node-wide, not per agent, so no combination of tags an agent may later carry can make a host's key ambiguous.

4. **One agent socket, signing with the key its destination names.** The mechanism is one socket that signs by destination, not a socket per key with an `IdentityAgent` per `Host` block. After the client's session-bind, the socket knows the connection's `address:port` from the tunnel the proof matched. It then lists only the key the agent's carried tags name for that destination, and signs only with that key. Before a session-bind it lists no key. So a host is offered one key, the one its tag names, and never sees another's public key or costs a `MaxAuthTries` failure. The key is read from the tags the agent carries at each request, as the destination already is, so adding or removing a tag holds at once, with no rewrite of the agent's ssh config. A key is resolved when a session first needs it and held in pao's memory for the run, never written and never in the agent's view.

   Per-key sockets were rejected. An ssh `Host` block matches the name the client typed, not the address and port the proxy reaches: an alias, a `HostName` or an IP written another way picks another block, and `Host` cannot tell two ports of one address apart. The socket would still have to check the destination at signing (ADR-0125), so the key choice would live in two places, one of them a file the agent reads and its tags can outgrow mid-run.

5. **What stays.** Keys are pao secrets served only on the socket, never read from the pao user's `~/.ssh`. A run with no ssh of its own, a task's one-off, still reaches its tags' ssh destinations and gets no signature. A tag's ssh hosts stay apart from its exec `hosts`. ADR-0125's acceptance criterion applies to every key: it signs only for a live session to a destination a carried tag names with that key.

## What this ADR deliberately does NOT decide

- Keys from the pao user's `~/.ssh`, or any source but pao's secrets.
- A per-host login user. The user is the agent's ssh command's, as today.
- Several keys for one host (offered in turn). One host, one key.

## Consequences

An operator can give each host its own key and scope each key's remote account on its own. A host is offered only its key. The cost is that every existing tag with `ssh` must be rewritten when this ships, since the old forms are refused rather than read, and a node with ssh grants does not start until it is. The tag read tools and the UI show each ssh host with its key.

This amends ADR-0104 point 5 and keeps ADR-0125's signing bound, now per key. It supersedes nothing.
