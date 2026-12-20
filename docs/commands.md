# Running commands on a host

pao's `exec` tool lets an agent run a bounded set of commands on a host without being handed a shell (ADR-0063, ADR-0064, ADR-0074). A tag in `pao.yaml` names the hosts it reaches, as `user@address`, and the commands that may run there. The node's `hosts:` map says how pao connects to each one. Carrying the tag lets an agent call `exec` on those hosts. pao runs each command itself, over its own ssh connection, and the agent never holds the key.

## A tag that reaches hosts

```yaml
secrets:
  - name: web-key
    file: keys/web           # the private key pao connects with

hosts:
  deploy@web1:               # the login user on the host, at its address
    key: web-key
    known_hosts: |           # web1's own host key, under its bare name
      web1 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA...
  deploy@web2:
    port: "2222"
    key: web-key
    known_hosts: |
      web2 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5BBBB...

tags:
  web-pkg:
    exec:
      hosts: [deploy@web1, deploy@web2]
      allow:
        - binary: apt-get
          sudo: root
          subcommands: [update, upgrade]
          flags: [-y, -q]
          env: [DEBIAN_FRONTEND=noninteractive]
        - binary: systemctl
          subcommands: [status]
          args: ["nginx", "postgresql"]
      deny:
        - binary: apt-get
          subcommands: [purge, autoremove]
```

One tag's `allow` and `deny` apply on every host it names. A different set of commands on a host is a different tag.

- **`hosts:` on the node,** keyed by `user@address`:
  - The user is a specific, non-privileged account. Root only where a host names it.
  - The address is a name or a dotted IPv4 address, written in lower case.
  - `port` is optional and defaults to 22. `shell` is the grammar of the user's login shell, `posix` (the default) or `bash`.
  - Every host a tag's `exec` block names must have an entry here, or the configuration is refused.
- **`key`:**
  - A secret, held as any other is, read for each run alone, and removed when the run ends.
  - It must be the host's own: not injected through the egress proxy, and not a server's or a channel's credential.
  - No task may name it, and no agent is given it.
- **`known_hosts`:**
  - The host keys pao trusts, written under the bare address with no port, as `<address> <type> <key>`. `ssh-keyscan` prints them; drop the port and any hashing. Several names on one line, comma-separated, are fine, as long as one is the host's address.
  - pao never trusts the first key a host offers. A host whose key does not match is refused before pao authenticates to it.
- **`allow`:** each rule admits one binary, named exactly as the command writes it, with only the components it lists. Anything else the command carries is not admitted.

  | Field | What it admits |
  |---|---|
  | `sudo` | The command under sudo as that user (`root` for sudo's default), and also without sudo. |
  | `subcommands` | The first positional argument. When the rule names any, one of them must be given. |
  | `flags` | Options that take no value. A cluster such as `-yq` is admitted when each flag in it is. |
  | `options` | Options that take a value, mapped to the values admitted: `{-t: [bookworm-*]}`. |
  | `args` | Patterns the remaining arguments must each match. `*` is any run of characters and `?` any one. Empty admits no arguments. |
  | `env` | Environment assignments: `NAME` for any value, or `NAME=VALUE` for exactly that one. |
  | `via` | The wrappers `timeout`, `nice` and `nohup`. |
  | `redirects` | Patterns over a redirection as written, such as `2>&1`. This matters for a command run through `sh -c`. |
  | `any_flags` | Every option, with none taking a value. This trusts the binary with whatever its options can do. `apt-get -o` can run a command as root, which is why options are otherwise admitted one by one. |

- **`deny`:** the not-allowed set, for commands the user could run but must not run here.
  - A deny rule names a binary, and optionally subcommands, flags, argument patterns, or `sudo` (`any`, or a user).
  - Unlike an allow rule, a component it leaves out matches anything.
  - It reads every argument, and catches a flag inside a cluster (`-f` in `-rf`) or cut short (`--recur` for `--recursive`).
  - It refuses even what a rule admits, and it binds the operator's own calls too.

The login user's own account controls on the host stay the lower fence: what that user may do there, sudoers included. The tag's scope is a second fence above it.

A host that is this node itself (`localhost`, its own names or addresses, a loopback address) as the user pao runs as is refused at load. When a run starts, pao resolves the address, refuses it again if it turns out to be this node and the user is pao's own, and connects to the address it checked.

A host that is this node as another user needs an sshd here that lets that user log in with the key.

## Giving the tool to an agent

pao's MCP surface has one `exec` tool. An agent reaches it by carrying a tag with an `exec` block (ADR-0065), in its agent file:

```yaml
# agents/ops.yaml
name: ops
profile: claude-code-sonnet
tags: [web-pkg]
```

An agent without such a tag is not offered the tool, and a call to it is answered as one to a tool that does not exist. A one-off reaches it when its task carries the tag.

The hosts an agent reaches are those named by the tags it carries, and no others. A tag in the registry may list the tool, `tools: [exec]`, which offers it but reaches no host: only a tag's `exec` block names hosts ([running.md](running.md), "Tags"). A danger group naming `exec` on a tag, or a call of it by a `matches` entry, binds every call to the tool.

## What happens to a call

The tool takes a host and one command, `{"host": "deploy@web1", "command": "sudo apt-get update -y"}`.

- **The host is required.** A call that names none, or not as `user@address`, is refused, and the agent is told to use its shell for a command here. `exec` runs nothing on this node except over ssh.
- **The host must be one a carried tag names.** Otherwise the call is refused outright, never asked, whatever was remembered before.
- **One simple command per call.** No `;`, `&&`, `|` or redirections: run them one at a time. No assignment in front of the command; `env NAME=value` covers that. No `ssh` on to another host; name that host in another call.
- **What runs is checked.** A command that runs another is followed into the one it runs. `sudo apt-get update` is checked as `apt-get update` under sudo, and `sh -c 'a && b'` as `a` and `b`. Each must pass.
- **The decision:**
  1. A deny rule in `policy.json` or a tag's `policy`, or the deny set of any carried tag naming the host, refuses the call outright, with the reason. A deny wins over every admit.
  2. A command no carried tag naming the host admits is put to the operator, with the reason beside it. An unattended run, where no one answers, is refused.
  3. A command a carried tag admits runs without a question only for a task under standing authorization ([tasks.md](tasks.md), "Running unattended"), and only when a tag that admits it is listed in `unattended_tags` and carried by the task. A command only an attended tag admits is asked. Otherwise the operator is asked, as for any action.
  4. Answering "always" remembers the exact command on that host, by its components, never as a pattern. It admits nothing on another host. Answering `/pao always <question> any` remembers it with any arguments, still only on that host, as for a shell command ([tasks.md](tasks.md)). The UI's Approvals page lists what is remembered and takes an approval back.
- **A rule or group matching the host.** A deny or ask rule's `match`, and a danger group's `matches`, read the call's input, the host included, so either can fence one host: `match: '"host":"deploy@web2"'`.
- **The output** comes back to the agent as data, with the exit status.

## Scripts

An agent can run a script from its own working directory on the host:

```json
{"host": "deploy@web1", "command": "bash --dry-run", "script": "ops/maintain.sh"}
```

- **What runs:** `command` names the shell (`sh`, `bash` or `dash`) and the script's arguments. pao reads the script once and runs `<shell> -s -- <arguments>` on the host, with those bytes on its stdin. The bytes the operator approved are the bytes that run, even if the file changes afterwards.
- **What pao reads:** the script must be a regular file of at most 1 MiB, beneath the agent's working directory. A path that leaves the directory, by `..`, an absolute path or a symbolic link pointing out, is refused. Only an agent with a working directory can run one.
- **The decision:** a tag's rules never admit a script, since they can't see its code. A script is always put to the operator, with its text beside the question (the first 2000 characters).
  - Answering "always" remembers the script by its content hash, with its shell, its arguments and the host. The same bytes run unasked next time on that host, including unattended. An edited script, or the same one on another host, is asked about again.
  - A script that may run another file's code is never remembered, because its hash does not cover that code. That covers:
    - sourcing one (`. lib.sh`), running one by path (`./helper`) or through an interpreter, `eval`, or a command named by a variable;
    - changing where a later command is found or what it loads: setting `PATH`, `LD_PRELOAD`, `HOME` or any other variable outside a few plain settings (`LANG`, `LC_*`, `TZ`, `DEBIAN_FRONTEND` and the like, or a name in lower case, the script's own variable by convention), whether in front of a command, with `export`/`declare`, or through `env` or `sudo`;
    - the builtins `alias`, `hash`, `enable` and `trap`.

    pao errs towards finding such a script; it only costs the "always".
- **A script already on the host,** named in `command` (`bash /opt/maintain.sh`), is just a command. A tag's rules never admit it, and nothing pins its bytes, so it is asked about every time. The same goes for any program named by its path: "always" is never offered for it, since what the path names can change. A tag's rule can still admit a fixed path the operator names, such as `binary: /usr/sbin/service`.

## Limits

A run is capped in time, output and how many run at once on the node:

```yaml
gate:
  exec:
    timeout: 10m        # the default
    max_output: 1048576 # bytes, stdout and stderr together; the default
    concurrent: 4       # the default; one more is refused, not queued
```

A run past a cap is ended, with everything it started, and the agent is told which cap it hit (`timeout`, `output-cap` or `busy`).

A run whose agent goes, by a kill, a cancel or a pause, is ended with it. Its partial output is kept in the agent's working directory, under `pao-exec-canceled/`, marked incomplete, with the task's id. A one-off's runs are ended before its working directory is harvested, so the harvest takes that output to the task's owner. Where it can't be kept, it is written to pao's log instead.

The connection reads no ssh configuration. It forwards nothing, opens no terminal and never prompts, so a `sudo` that wants a password fails at once instead of waiting.

Not in this version: pipes or redirections run by pao itself.

## Upgrading from `command_grants`

Before ADR-0074, each command grant was its own tool, `exec__<tag>`, bound to one host. That shape is gone, with no compatibility layer:

- A configuration that still has `command_grants:` is refused at load, naming the key. Move each grant's `host`, `user`, `port`, `shell`, `key` and `known_hosts` to `hosts.<user>@<host>`, and its `allow` and `deny` to `tags.<tag>.exec`, with `hosts: [<user>@<host>]`.
- A tag listing `exec__<tag>` is refused. List `exec` instead, or give the tag an `exec` block.
- A deny or ask rule for `pao.exec__<tag>` in `policy.json` is refused at start, since it would no longer match anything and a deny would silently lapse. Rewrite it for `pao.exec`, matching the host, or remove it.
- An "always" remembered for `pao.exec__<tag>` is dropped from `policy.json` at start. The operator is asked again, and a new "always" is remembered on the host.
