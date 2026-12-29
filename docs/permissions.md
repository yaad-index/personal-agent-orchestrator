# Permissions and confinement

Every call an agent makes goes through pao's gate. The gate decides by the call's danger level and the agent's permission mode, the node's deny and ask rules, and what the agent owns. Confinement, the agent's own view of the filesystem and network, is the fence behind it. This page covers both.

## An agent's permission mode

Every action carries a danger level, and an agent runs in one of four modes, which decide what the gate does with an action by its level (ADR-0094, ADR-0105). The level is green (no risk), yellow (some risk) or red (outright dangerous). It is a property of any action: a shell command, by the program it runs; a tool, by its name, pao's own and an upstream server's included; an exec call, by the command it runs on its host.

| | green | yellow | red |
|---|---|---|---|
| **ask** | ask | ask | ask |
| **auto** | run | ask | ask |
| **skip** | run | run | ask |

- **ask**, the default, sends the remaining decisions directly to the operator.
- **auto**, for an operator who is there: green runs unasked; yellow and red are asked.
- **skip**, for an operator who is away: green and yellow run unasked; red is asked, and denied once `ask_timeout` passes with no answer.
- **plan**: only a read runs. This is pao's gate, not a backend's own plan mode. Every other action of the agent's own, and pao's tools on files, are refused with the reason, even one an allow rule, a remembered "always", a task or its own working directory would let run. pao's other tools and its exec tool are gated by their level as in ask mode.

A deny rule and an ask rule come first, in every mode. Then a red action is put to you, in every mode, ahead of an allow rule, a remembered "always" and a task's standing authorization: you answer it for this once, nothing is remembered, and the same action is asked again next time. A green or yellow action goes through what it always has (an allow rule, a remembered "always", a task's standing authorization, the agent's own files, the grants of an exec call, a read), and the mode decides what is left. An "ask" in the table means pao asks you directly.

What is red and yellow is the node's to set, in named groups, each with a level (ADR-0106). An action no group names is green. Several groups may share a level.

pao ships these groups:

| group | level | names |
|---|---|---|
| `disk-destructive` | red | `mkfs` and `mkfs.*`, `wipefs`, `fdisk`, `sfdisk`, `parted`, `dd`, and `rm` with both `-r` (or `-R`, `--recursive`) and `-f` (`--force`), not `rm` alone |
| `power` | red | `shutdown`, `reboot`, `poweroff`, `halt` |
| `privilege` | red | `sudo`, `su`, `doas`, `pkexec` |
| `control-plane` | red | `pao.spawn`, `pao.kill`, `pao.create_operator_task`, `pao.promote_operator_task`, `pao.set_operator_trigger`, `pao.fire_trigger`, `pao.node_admin.set_operator_trigger`, `pao.node_admin.fire_trigger` |
| `node-root` | red | `pao.node_root.*`: an agent's change to the node's keys (secret entries, access grants, the gate's own settings, remembered allows, proxied MCP servers) or to a setting they protect ([tags.md](tags.md#tags-that-manage-the-node)) |
| `node-admin` | yellow | `pao.node_admin.*`: an agent's change to the node's configuration, and its restart and update. A node-admin act that only reads (`read_tag`, `list_mounts`) is passed over by this group's pattern and is green |
| `public-writes` | yellow | nothing as shipped: the node's own tools that post publicly as you go here |
| `pao-writes` | yellow | `pao.route` and the task tools that create, promote, edit, cancel, comment on, accept or release a task |

Two things are classified outside the groups:
- Every upstream server's tool is yellow, unless its `risk` in the server's configuration is `read`, which makes it green. Only the node's own `risk` counts, not what the server says of its tool. A group naming the tool decides instead.
- A node-admin act the policy reads as a read (as shipped, `pao.node_admin.read_tag`, which lists tags or reads one, and `pao.node_admin.list_mounts`) is green: the shipped `node-admin` group's own `pao.node_admin.*` pattern passes over it. Any other group still raises it, whether it names the act in full, by a pattern you configured (`pao.node_admin.read_*`, or `pao.node_admin.*` in a group of another name or in a configured `node-admin` group that replaces the shipped one), or by a match on its input. It runs unasked as any read does, and the operator is not told of it; the log still records it.
- pao's tools on files (`pao.copy_file`, `pao.move_file`, `pao.remove_file`) on a file the agent doesn't own are red, and no setting changes that. They run with pao's reach, outside the agent's confinement. On the agent's own files they run as before.

`gate.groups` changes them. Each group is loaded by its name: a group you write replaces the shipped group of that name, and a new name adds one. Nothing else changes; adding a group never removes another.

```yaml
gate:
  groups:
    privilege: {}            # removed: sudo and the rest are green, unless what they run is not
    power:
      level: yellow          # moved: asked under auto, run under skip
      commands: [shutdown, reboot, poweroff, halt]
    builds:
      level: yellow
      commands: [make, "cargo*"]
      tools: ["pao.notes__*"]
    force-push:
      level: red
      flagged:               # git only with --force or -f
        - command: git
          flags: [[--force, -f]]
      description: Rewrites a branch others may have built on.
    shared-notes:
      level: red
      description: Deletes a note others read too; it can't be brought back.
      matches:               # only the calls whose input matches
        - {tool: pao.notes__delete_note, match: '"folder":"shared"'}
```

A group names tools (by name or a pattern), programs (by name or a pattern, `mkfs.*`), and `flagged` programs, named only when they run with every option listed. Each entry of `flags` is one option in its spellings: `[[-r, -R, --recursive], [-f, --force]]` is `rm -rf`, `rm -r -f` and `rm --recursive --force`. A one-letter option counts among others (`-rf`); a long one counts whole. Nothing after `--` is an option. A group that names something needs a `level`: `green`, `yellow` or `red`. A group with nothing in it, or level `green`, removes the shipped group of its name. `matches` names a tool only for the calls whose input a regular expression matches, read as JSON with sorted keys, as a rule's `match` is.

A group may carry a `description`: what allowing what it names does, in plain words. A red group that names something must have one, and pao refuses to start without it. Every shipped group has one, yellow ones included.

A line's level is the highest of every program it runs, including those it runs through `sudo`, `sh -c`, `ssh` and the wrappers pao follows. So with `privilege` removed, `sudo make install` is green, and `sudo rm -rf /srv` is still red, from `disk-destructive`. A wrapper never makes a red program green. The same groups decide a line run here and one sent over ssh, and an exec call.

A question about a yellow or red action starts with the description of every group naming it, not only the one that set its level: `sudo reboot` states both `privilege` and `power`. It says which group made an action red, so you can find it and change it.

Removing a group whose programs are shell commands leaves the confinement as the fence for them, or for a line sent over ssh, the remote account and its key. Removing `control-plane` leaves no fence at all: those are pao's own tools, run by pao outside any confinement, so whether an agent may spawn, kill or fire a trigger unasked is then only your judgment.

`gate.levels` and `gate.auto_floor`, the older settings, are still read: what they name is yellow (`gate.levels.yellow`) or red (`gate.levels.red`, `gate.auto_floor`) on top of the groups, as groups named after the setting.

Every question carries `gate.ask_timeout`: unanswered when it passes, it is denied, and the agent is told so and moves on. An answer after that does not bring the action back; let the agent try again. The default is `10m`. `0` waits a day, as long as pao lets a question wait: a backend gives the gate hook a finite time and lets the call through when the hook doesn't answer, so the wait is long, never endless.

Set the mode in the agent's file, or in a tag, so every agent carrying it shares it:

```yaml
# agents/notes.yaml
mode: auto

# pao.yaml
tags:
  look-only:
    mode: plan
```

A profile can't set a mode. When the agent's own mode and its tags' modes differ, the most restrictive one wins: plan, then ask, then auto, then skip. So adding a tag can only tighten an agent. Only the operator may give an agent a tag that carries auto or skip mode: a launcher other than the operator that spawns an agent with one, is refused.

The operator sets an agent's own mode while it runs, temporary agents included, and it applies from the agent's next call. A question already pending stays as it was put.

- On the **Agents** page: the **Mode** on each agent. Auto and skip ask you to confirm first.
- From chat: `/pao mode <agent> [ask|auto|skip|plan]`. Without a mode it shows the current one.
- From the command line: `pao agent mode <agent> [ask|auto|skip|plan]`.
- Over the API: `GET` and `PUT /v1/agents/{name}/mode`, with `{"mode": "auto"}`.

A configured agent's file is rewritten with its comments kept, so a restart keeps the mode. A temporary agent's record is kept the same way, so a restart takes it back in the mode it was set to.

A temporary agent can be launched in a mode: **Mode** on the launch form of the **Agents** page or a profile's page, `pao spawn --mode auto`, or `mode` in the spawn request. Only the operator launches one in auto or skip mode; an agent launching another may give ask or plan.

Each of these shows the mode set on the agent and the mode in effect. Where a tag makes them differ, it names the tag, for example "set to auto mode; in effect it is ask, from tag careful". A mode in its file saved from the UI applies to a stopped agent at once, and to a running one when it next stops. An edit by hand applies at pao's next start. The **Agents** page and `/pao agents` show a mode other than ask.

An agent in auto or skip mode has its shell lines run whether or not pao can resolve them: `python3 -I`, a variable, a substitution or a glob is not put to you for that. A line pao resolves takes the level of the programs it runs, including those it follows into `sudo`, `sh -c` and `ssh` and the wrappers around them. A line pao can't resolve is never raised to yellow; it is only checked for red program names, each word before its first `ssh` as run here and each word after it as sent to another host. So `eval "$X"; mkfs.ext4 /dev/sdb` and `eval "$X"; ssh web1 sudo reboot` are asked. A flagged program, `rm -rf` among them, is red only in a line pao resolves: in a line it can't, pao reads words, not arguments.

The level is a seatbelt against the agent's mistakes, not a fence: it reads the text of a line, and an agent steered by what it reads can hide a red command in a line that reads green. Nor can it see a command that reaches a host on stdin (`ssh host sh < script`, a heredoc), or a script copied over and then run by its name.

An action auto or skip mode lets through is marked `mode`, never `operator`, so it never counts as the operator's answer.

The sandbox is the fence. Every agent runs sandboxed where the node can sandbox, unless it is set unconfined (below), whatever its mode: ask, plan, auto or skip, configured, temporary or a task's one-off. The mode decides only what the agent is asked, never what it sees. A sandboxed agent reaches the network only through its own proxy, and pao's state is hidden from it. It sees none of pao's home but what it needs to run:
- its working directory and its inbox;
- its backend's own home, its alone (for Claude Code, under `~/.pao.claude`), with what its profile inherits of the user's backend files shown there read-only;
- read-only: the `pao` binary its gate hook runs, the program its profile starts, and its backend's directory in its working directory (`.claude`, made at its start if there is none). A setting there could turn the gate hook off, so it can't be changed from inside.

Everything else in pao's home is absent: dotfiles, `~/.ssh` (but see below), `~/.config` and the rest. So a sandboxed agent has no `~/.gitconfig`, and nothing reaches the network but through its proxy. A working directory that holds pao's home is refused.

Inside the sandbox, only pao's own user is mapped, so host root is not: `sudo` and any other setuid-root program run without privilege, whatever the node's sudoers says. The groups pao's user is in are kept, though, so a group that is root by another road (`disk`, `lxd`, `libvirt`, or `docker` where its socket is reachable) would be root for the agent too. Don't give pao's user such a group.

Auto and skip are in effect only for a session that started sandboxed. An agent put in auto or skip mode while it runs is asked as in ask mode until it is restarted, and an agent running outside the sandbox is always asked so. `/pao mode`, `pao agent mode` and the **Agents** page say so: "not started confined, so it asks until it is". A pao restart takes a sandboxed agent back with its proxy served again where it was.

### Running an agent outside the sandbox

An agent runs outside the sandbox when its own file says so:

```yaml
# agents/notes.yaml
unconfined: true
```

Only the agent's own file can set it, never a profile. A temporary agent or a task's one-off is never unconfined: one set so is refused. An agent set unconfined sees the node user's whole filesystem, pao's home, `~/.ssh` and pao's state included. Its https goes through an open proxy of its own, which only fills its placeholders ([tasks.md](tasks.md)). In auto or skip mode it is asked as in ask mode. It cannot carry a tag with mounts: drop `unconfined` or the tag. If its backend shuts out a category it does not inherit, such as skills, only inside a sandbox, `pao config check` and its start refuse it. Each such agent has a standing notice: "Agent X runs outside the sandbox, as its file sets unconfined: true".

There is no setting for every agent at once: each exception is one configured agent, named in its own file.

A node that cannot sandbox starts only the configured agents whose own file sets it. Every other agent, every temporary agent and every task's one-off is refused: "this node cannot sandbox it: only a configured agent whose own file sets unconfined: true runs outside the sandbox; run pao where it can sandbox, which needs unprivileged user namespaces". A standing notice and a Caveats entry say the node cannot sandbox.

### Outbound connections

The proxy forwards HTTP and accepts CONNECT tunnels to the internet and home network by default (ADRs 0125 and 0130). This includes private IPv4 addresses and IPv6 unique local addresses. An agent can reach a home server without a network grant. A service that trusts all LAN clients will also trust a compromised agent. Package downloads and web requests need no profile entry or prompt. CONNECT can carry any protocol. The proxy fills placeholders only on the configured HTTPS hosts. The node log records the agent, run, host, port and connected IP for each outbound connection. The proxy does not cache content.

The proxy checks the resolved address on every new connection, including redirect destinations. It always blocks loopback, shared carrier, link-local and metadata addresses and the benchmarking range `198.18.0.0/15`. It also blocks the node’s own interface addresses, including the proxy bridge, by default. For NAT64 (`64:ff9b::/96`) and 6to4 (`2002::/16`), it checks both the IPv6 address and the embedded IPv4 address. Use the optional top-level `egress_lan` setting to block sensitive subnets or site-specific translation prefixes. Only an exact SSH destination on a carried tag can open a CONNECT tunnel through the node-address and configured LAN blocks. HTTP forwarding and HTTPS credential injection still enforce both blocks. For example, to exclude all private IPv4 and unique local IPv6 networks, set

```yaml
egress_lan: [10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, "fc00::/7"]
```

A compromised agent can send readable files, direct-mode login tokens and secrets delivered as values to any permitted destination. Limit what each agent can read.

### An agent's own ssh

A sandboxed agent, other than a task's one-off, can use the node’s key for SSH to destinations its tags name. A task's one-off gets no ssh. Configure the key, trusted host keys and a tag together.

```yaml
secrets:
  - {name: agent-ssh, file: /etc/pao/agent-ssh-key}

ssh:
  key: agent-ssh
  known_hosts: |
    build.example ssh-ed25519 AAAA...
    [files.example]:2222 ssh-ed25519 AAAA...

tags:
  homelab:
    ssh: [build.example, "files.example:2222"]
```

- `ssh.key` names a secret holding a private key, which is no other credential: not an exec host's key, not injected. pao holds it in memory and serves it to each agent on an agent socket, which only signs. The key itself is never in the agent's view. Authorize its public key on the hosts, for the user the agent should log in as.
- `ssh.known_hosts` are the host keys the agent's ssh trusts, beside every exec host's under `hosts`. The signing socket refuses unknown host keys. For a port other than 22, write the line as `[address]:port`.
- A tag's `ssh` lists hosts by address, `address` or `address:port` (22 by default). For agents carrying the tag, the proxy allows CONNECT to that exact host and port even when it resolves to the node’s own interface address or falls inside `egress_lan`, without a matching secret or `inject.hosts` entry. This holds for every agent carrying the tag, a task's one-off included, and on a node with no `ssh.key`: it follows the tags the agent carries at each CONNECT, so adding the tag is all it takes, also for an agent already running. Only the node key's signing is withheld from a one-off. The tunnel can carry any protocol. Other ports and aliases for the same IP remain subject to both blocks. The tag does not open loopback or other always-blocked ranges. The list is separate from the tag's `exec` hosts, so an exec tag doesn't widen to a shell.

The read-only `~/.ssh` contains the proxy configuration, trusted host keys and signing socket. The socket authorizes the node key only for a live SSH session to an exact tagged host and port. The client must support SSH agent session binding. A different port, an untagged host or an unverifiable session gets no signature. There is no temporary host grant or outbound prompt. A tunnel alone grants no use of the key.

Once the agent is on a host, what it does there is the remote user's to bound: scope the key's account. What a line sends to a host that would destroy it or raise privilege is red, and put to you in every mode (ADR-0105).

### A tag's folders

A tag can carry folders, which every sandboxed agent carrying it sees (ADR-0112). A durable folder, such as a clone or a shared data directory, belongs to the tag, so the agents that use it can come and go:

```yaml
tags:
  data-rw:
    mounts:
      - {folder: /srv/data, mode: rw}
  data-ro:
    mounts:
      - {folder: /srv/data, mode: ro}
      - {folder: /srv/reference, mode: ro, at: ref}
```

- **First use** — If the source folder is missing when the agent starts, pao creates it empty before mounting it, even for a read-only mount. The node user needs permission to create it.
- **Only a sandboxed agent:** a folder is put into the agent's own view, which only a sandboxed agent has: every agent not set unconfined, whatever its mode. An agent that would run unconfined does not start while it carries a tag with mounts, and the error names the tag: drop `unconfined` or the tag. An unconfined agent already sees the node's whole filesystem as the node user, so neither a mode nor a single writer could hold for it.
- **What a sandboxed agent sees:** every folder any tag mounts is hidden from every sandboxed agent at its own path, and an agent carrying a tag that names one sees it inside its home, its working directory, read-write or read-only as the tag says (ADR-0121). It is at the folder's own name there, `data` for `/srv/data`, or where `at` says, relative to the home: `ref` above. An agent whose tags name a folder more than once gets it read-write if any of them says so. As its sandbox hides pao's home, the agent also finds each of its folders in that home, at the same path below it, so a path written from the home, such as `~/data`, reaches the folder and not the small empty mount that hides the home. A folder whose place there is, holds, or lies inside something else the agent sees in the home, such as its backend's own directory, is left out there.
- **Its place in the home:** pao makes the place empty if it is not there. A place that already holds the agent's own files, or a file, is refused at the agent's start, naming it, and nothing there is removed: a mount would hide it. An agent with no working directory does not start carrying a tag with mounts. `at` is a relative path below the home, with no `..`. One folder goes to one place whichever tag mounts it, and two folders never go to one place or one inside the other: the config is refused at load if they would.
- **One writer at a time:** a folder is held read-write by one agent at a time. An agent that would hold it read-write while another does, or that would hold it read-write alone while another holds it read-write at all, does not start, and the error names who holds it. Readers are never held back. `concurrent: true` on a read-write mount lets agents share it read-write, for as long as every tag that mounts it read-write allows that. Two agents writing the same folder, a git working tree above all, can corrupt it or lose writes; that is on the operator and the agents that share it.
- **Changes wait for a restart:** a running agent's mounts are set when it starts and never change while it runs (ADR-0143). A tag taken away leaves its folder mounted, in its mode and still held, until the agent's next restart; a tag gained mounts its folder at the next restart; a tag's mounts edited in the configuration apply to the agents carrying it at their next restart. Each such change is said, and shown until a restart applies it: see [mount changes and cleanup](tags.md#mount-changes-and-cleanup). To cut an agent off from a folder now, restart it.
- **An agent that ends:** when an agent is stopped, killed or removed, pao lets go of every folder it held and removes the empty mount points it made in its home. What is in a folder is never touched.
- **Where a folder may be:** `folder` is an absolute path. It may not hold, or be inside, one of pao's own places: its state directory, its config file's directory, its templates and agents directories, or a secret's file. The config is refused at load if it does.
- **Harvest:** a tag's folder is mounted only in the agent's own view, and pao harvests a home after the agent has stopped, when the view is gone: the harvest holds the empty place, never the folder. Collecting a stopped agent is the same.
- **After upgrading:** an agent still running from before this keeps its folders at their own paths until it is restarted. Restart each sandboxed agent carrying a tag with mounts, so it sees them in its home.

#### A memory folder

A mount may also hold the memory of every agent that carries its tag (ADR-0116). `memory` names a folder within the mount, relative to it (`.` is the mount itself):

```yaml
tags:
  reviewer:
    mounts:
      - {folder: /srv/reviewer, mode: rw, memory: memory}
```

An agent carrying `reviewer` keeps its memory in `reviewer/memory` in its home, which is `/srv/reviewer/memory` on the node, so what it learns outlives each disposable one-off. This is the backend's own auto-memory, relocated: for Claude Code, pao sets `autoMemoryDirectory` (and turns auto-memory on) in the settings it passes the agent, beside its status line and hooks, leaving the operator's own settings as they are. For [configured Codex agents](codex.md#native-memory) pao enables native memory automatically and points it at the same in-session mount. This can trigger additional model requests. Give each backend its own folder because the file formats differ. pao's memory driver is not involved.

- **Read-write only:** memory is read and written, so `memory` on an `ro` mount is refused at load. It must stay inside its mount: an absolute path, a `..`, or a link that leads out of the mount is refused at load.
- **One memory folder per agent:** a tag names one at most, and an agent takes one at most. Two memory-naming tags on one agent are refused wherever its tags are put together: at load for a configured agent's tags; at spawn, with the requested tags, refused with the reason; at a task's dispatch, where the one-off is refused and the task waits, its log saying why; at `pao agent tags --add`, refused with the reason; and at every start. Carry one of them only.
- **Sandboxed only, as every mount:** an agent that would run unconfined does not start while it carries a memory tag, as for any tag with mounts.
- **Writers:** a memory folder follows the mount's write rules: one agent at a time unless the mount is `concurrent`, in which case several agents write one memory folder at once, at the risk that brings.
- **A memory tag taken away:** the folder stays mounted until the agent's next start, as every mount does, so pao restarts that agent's session at once, a temporary agent's too, in the working directory it has, and the new session's memory follows the tags it carries now. A task's one-off is not restarted, since a new session would not hold its task: its run is paused, the one-off removed, and you and the task's owner are told; resume the task to dispatch it again.

## An agent's own working directory

An agent reads and writes the files in its own working directory without the gate asking anyone (ADR-0085): `Read`, `Write`, `Edit`, `MultiEdit` and `NotebookEdit` on a file there are allowed, shown as `workdir`. A deny or an ask rule still comes first, and so does a task's standing authorization that no longer holds. Everything that leaves the directory is gated as before: a file outside it, another agent's directory, a shell command (even one that only touches the directory), a command run through pao, the network.

What counts as inside is where a file really is: the path is resolved through every symbolic link first, so a link pointing out, or `..` out, is outside. A few places inside stay gated, because writing there would reach past the directory:

- the backend's own settings (`.claude`, anywhere in it), which could change the agent's hooks and so its gate;
- `.git`, whose hooks run on the next git command;
- a file with a second hard link, which may be a file outside under another name;
- pao's own places, where a working directory holds them: its state, its configuration's directory, the profiles and agents directories, skills sources and secret files. An agent editing its own agent file could raise its own tags. A temporary agent's directory, which is inside pao's state, is its own.

A configured agent's working directory is whatever its file names. Give it a directory of its own: the agent owns everything in it.

### Its inbox, and copying, moving and removing its files

What is sent to an agent is kept in its inbox, a directory of its own in pao's state, outside its working directory. The agent owns its inbox as it owns its working directory, under the same rules (ADR-0086). Another agent's inbox, and the rest of pao's state, stay gated.

pao offers every agent three tools for its own files, which run unasked:

- `copy_file` copies one file, any content, to a new path: an attachment from the inbox into the working directory, say. The copy keeps the file's mode.
- `move_file` moves one file to a new path.
- `remove_file` removes one file.

Each takes absolute paths. A copy or a move never replaces a file already there, and directories missing on the way are made. A path that isn't one of the agent's own files is refused, not asked. The agent's shell, which is asked as before, is the way to anything else.

Media in the inbox is still removed after `inbox_days`, wherever in the inbox the agent has put it.

### Sending its files to its user

Every agent also has `send_file`, which sends one or more of its own files to its user, with optional words (ADR-0118). Unlike the three above it doesn't run unasked: it's green, so it runs in `auto` mode and is asked in `ask` mode, like any green tool. A group in `gate.groups` naming `pao.send_file` changes its level. A path that isn't one of the agent's own files is refused, not asked, whether the file is missing or someone else's. [Channels](channels.md#files-an-agent-sends-its-user) has where the files go and what may be sent.
