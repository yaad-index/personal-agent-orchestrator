# The command line and chat commands

`pao` is both the node and its client. `pao run` runs the node. Most other commands talk to a running node as the operator, and a few read the configuration files themselves. Each command's flags are in `pao <command> --help`.

## Reaching the node

A command that talks to the node reaches it at `http://127.0.0.1:7744` by default. `--url`, or `PAO_URL` in the environment, names another address. It sends the operator's token, read from the variable `--token-env` names, `PAO_TOKEN` by default. The token is never given on the command line.

```sh
export PAO_URL=http://127.0.0.1:7744
export PAO_TOKEN="$(cat /etc/pao/token)"
pao agents
```

`pao agents` shows recovery instructions for a missing ChatGPT
login or a failed Codex startup login check. Run the displayed command
as the node user and retry the start to clear the failure. A blank
diagnostic does not confirm that a session is still valid. Codex handles
refresh and pao does not poll the provider.

## The commands

**The node and its configuration.** These read the files named, and need no running node.

| Command | What it does |
|---|---|
| `pao version` | Print the build version. |
| `pao run <config>` | Run the node. |
| `pao config check <config>` | Check the configuration, every profile, and every channel's options, as a start would. It refuses agent files and `agents_dir`, which are withdrawn ([agents.md](agents.md#moving-from-agent-files)). |
| `pao config migrate-profiles <config> [--apply] [--name source=profile] [--assign trigger/<name>=<profile>] [--rollback <backup>]` | Convert sources to profiles and cut over ([Migrating legacy launches](#migrating-legacy-launches)). Plans only without `--apply`. |
| `pao config migrate-workflows <config> [--apply] [--name profile=basic] [--rollback <backup>]` | Reduce profiles that carry a workflow to provider-model pairs, moving what they carried to tags and skills ([Reducing profiles](#reducing-profiles-to-provider-model-pairs)). Plans only without `--apply`. |
| `pao config sync <config> [--branch b] [--no-reload]` | For a configuration folder that is a git working tree: fetch, validate the new tip in a scratch checkout, fast-forward the folder to it, and reload the node ([running](running.md#a-configuration-folder-in-git)). |
| `pao config rollback <ref> <config>` | Validate an older commit, tag or branch, move the folder to it (detached) and reload. |
| `pao upstream authorize <config> <server>` | Authorize an MCP server whose credential is an OAuth refresh token, once, in a browser. |

**Agents.**

| Command | What it does |
|---|---|
| `pao reload` | Read the configuration again and put it in effect without a restart ([running](running.md#reloading-the-configuration)). |
| `pao mounts list [--agent <name>]` | List the folders tags mount into running agents, the changes waiting for an agent's restart, and the leftovers no live agent owns ([tags](tags.md#mount-changes-and-cleanup)). |
| `pao mounts clean [--yes]` | Remove the leftovers, after showing them and asking unless `--yes`; never what is in a folder ([tags](tags.md#mount-changes-and-cleanup)). |
| `pao agents` | List every agent, with its status flags. |
| `pao agent start\|stop\|restart <name>` | Start, stop or restart an agent. A stopped agent starts again at its next message. A task's one-off has end only. |
| `pao agent tags <name> --add <tag> --remove <tag>` | Change the tags an agent carries, from its next call. |
| `pao agent mode <name> [ask\|auto\|skip\|plan]` | Show or set an agent's permission mode, from its next call. |
| `pao spawn <profile> [--name <name>] [--tag <tag>...]` | Start an agent from a profile, with its tags. |
| `pao kill <name> [--no-collect]` | End an agent, harvesting it first unless `--no-collect`. |
| `pao collect <name>` | Harvest a stopped agent you launched without ending it: its working directory is copied and it stays, to start again. |
| `pao message <agent> <text>` | Send one message as the operator, without waiting for the answer. |
| `pao chat --to <agent>` | Talk to agents on the node's local channel. |
| `pao watch <agent>` | Follow an agent's output. |
| `pao attach <agent> [--read-only]` | Attach to an agent's terminal on this node. |
| `pao view pause\|resume <agent>`, `pao view backtrack --level <n> <agent>` | Hold an agent's output back from the view, let it through, or show its recent past again at a higher level. |
| `pao harvests list\|show\|cat\|rm` | Read and delete what killed agents left. |

**Channels and output.**

| Command | What it does |
|---|---|
| `pao channel default <channel> [<agent>]`, `pao channel defaults` | Set, clear or list each channel's default agent. |
| `pao bindings list\|add\|remove` | List, add and remove the standing places an agent's output goes. |
| `pao stream <agent>` | Bind an agent's output to one channel, or clear it. |
| `pao inbound rejected` | List the messages pao did not act on. |

**People and access.**

| Command | What it does |
|---|---|
| `pao identity subjects`, `add`, `remove` | List, add and remove people. |
| `pao identity operator <name>` | Make a person act as the operator, or stop it. |
| `pao identity invite <name>`, `invites`, `uninvite <id>` | Issue an invitation a person answers with `/register`, list them, and revoke one. |
| `pao identity bind <provider> <sender> <name>`, `revoke`, `bindings` | Tie a chat account to a person directly, untie it, and list them. |
| `pao identity permission <name> [<channel>]` | Set the person's base channel. Notifications and permission asks follow it unless overridden in Access. |
| `pao identity tags <name>` | Change the tags a person holds. |
| `pao identity skills <name> [<dir>]` | Set or remove a person's own skills source. |
| `pao identity chat-level <name> [info\|warn\|error]` | Set the least level of pao's notices shown in the person's chat; left out, back to the default, warn, with info kept only in the folder. Every notice is kept in their operational folder whatever it is ([Notices](notices.md)). |
| `pao access grants`, `grant <subject>`, `revoke <subject>` | List, give and take away what the operator or an agent may reach. |

**Tasks, triggers and budget.**

| Command | What it does |
|---|---|
| `pao tasks list\|show\|create\|cancel\|resume\|comment\|edit\|release\|accept\|priority\|promote` | Make and look after tasks ([tasks.md](tasks.md)). |
| `pao triggers list\|show\|set\|remove\|fire\|resume\|key\|accept` | Make and look after triggers ([tasks.md](tasks.md#triggers)). |
| `pao budget show` | Show each account's budget and available window reset times ([budget.md](budget.md)). |

`pao hook` is the backend's gate hook, which pao sets up for each agent. It is not for running by hand. It asks the gate for the agent whose token is in `PAO_AGENT_TOKEN`, so run outside a session pao started it is refused, and setting `PAO_AGENT` does not change who is asking.

## Migrating legacy launches

Use `pao config migrate-profiles` to convert legacy launch definitions to profiles (ADR 0136). Stop the node after active runs have finished and their work has been harvested. Preview the plan, resolve collisions with `--name` and ambiguous assignments with `--assign`, then repeat the same options with `--apply`.

```sh
pao config migrate-profiles pao.yaml
pao config migrate-profiles pao.yaml --name weekly=claude-weekly --assign trigger/nightly=claude-opus
pao config migrate-profiles pao.yaml --name weekly=claude-weekly --assign trigger/nightly=claude-opus --apply
```

- Each source's effective settings, its account override included, become a profile file in `profiles_dir`. The profile carries the runtime, instructions, workdir source, tools, levels, budget, message prefix and compaction policy, and no tags. A profile of the same name that sets the same is reused. One that sets something else is a collision: it is reported and never overwritten, and `--name source=profile` picks another name. Sources are never merged into one profile, so each keeps its own harvest history.
- A trigger, and each task still to run or to copy from, that named no profile gets the profile of the one source that carried all its tags. Where several sources matched or none did, the migration stops until `--assign trigger/<name>=<profile>` or `--assign task/<id>=<profile>` chooses. A drafted task is left for you to choose before it is promoted. Tags the matched source used to add are listed and not granted; add them after review. Every tag is checked against the tags registry and an undefined one is named, with the nearest registered tag.
- Each harvest that names a source, and each older one whose agent name was generated from one, is attributed to the source's profile. Its ID, files, provenance, access limits and seed links are unchanged; a harvest of unknown origin stays unattributed and is still reached by ID.
- With nothing wrong, `--apply` keeps the originals and the conversion map in `<state_dir>/migration/sources-<time>/`, writes the profiles and rewrites, removes the retired directory setting from the config and moves the sources directory into the backup. Any failure puts the originals back. `--rollback <that directory>` undoes a completed migration.

After the cutover a leftover directory setting, or a trigger that still names a source, is refused with a message that names this command.

## Reducing profiles to provider-model pairs

`pao config migrate-workflows` maps each profile that carries a workflow to a basic profile plus a tag and a skill (#914). Stop the node after active runs have finished. Preview, resolve a collision with `--name`, then repeat with `--apply`.

```sh
pao config migrate-workflows pao.yaml
pao config migrate-workflows pao.yaml --name reviewer=codex-reviews --apply
```

- A profile is a workflow profile when it has instructions text in its workdir files, `launch_tools` beyond `Bash` and `Read`, or a sandbox mode in its startup command. Others are left as they are.
- The basic profile keeps the backend, model, account, startup (without the sandbox options), transcript, `share_login`, workdir source and the rest, and grants `Bash` and `Read`. It is named `<backend>-<model>-<account>`, or by `--name`. Profiles that reduce to the same settings share one. A profile of that name that sets something else is a collision: it is reported and never overwritten.
- The instructions text becomes a skill of the profile's name, written to the skills source and its index. The profile keeps an empty instructions file, which the skills are delivered into.
- The extra tools and the sandbox mode become a tag of the profile's name (with `-workflow` added when that is the name of a profile that remains), added to `tags:` in the config with its comments kept. A tag that exists and is defined otherwise is a problem.
- A trigger, and each task still to run, that named the profile names the basic profile and carries the tag. Tags are checked against the registry. A task being run stops the migration until it finishes.
- `--apply` keeps the originals and the map from each old profile to its basic profile, tag and skill in `<state_dir>/migration/`; `--rollback <that directory>` undoes it.

## Chat commands

**Upgrade note.** Chat now reserves `channels`, `profiles`, `start`,
`stop`, `restart`, `collect` and `harvest`.
Before upgrading, rename any configured profile or persistent agent
with one of these names. Otherwise the node cannot load its
configuration. Existing temporary agents with these names can keep
running, but `/pao <name> <message>` no longer reaches them.

In a chat, pao's commands start with `/pao` (`/pao@<bot>` in a group whose bot sees only commands addressed to it). `/pao help` lists the ones you may run. You can [control your own agents](tags.md#control-after-launch) while you hold an eligible tag they carry. On a channel you own, you can use `stream`, `bind`, `unbind`, `bindings` and `view` for agents you reach. People can also list their own agents, profiles and tags, launch for themselves and manage channels they added ([channels.md](channels.md), "A channel's owner steers it").

| Command | What it does |
|---|---|
| `/pao <agent> <message>`, `/pao tag <tag> <message>` | Message one agent, or every agent with a tag. |
| `/pao agents` | List your own agents. |
| `/pao profiles` | List available profiles and held tags. |
| `/pao channels` | List channels you added. See [channel management](channels.md) for add, set and remove. |
| `/pao spawn <profile> [--tag <tag>...] [name] [--take-over] [--seed <harvest\|latest>]` | Start an agent for yourself on this channel. Only operators can use `--take-over` and `--seed`. |
| `/pao start <agent>`, `/pao stop <agent>`, `/pao restart <agent>` | Change the running state of an agent. |
| `/pao collect <agent>` | Harvest a stopped agent and leave it registered. |
| `/pao harvest <id> [path]` | Show the harvest summary or get a file by path. Use the ID from the collect or kill reply. There is no personal harvest list. Named operators also see only their own harvests in chat. Use the admin UI or API for ownerless harvests or those of other users. |
| `/pao kill <agent> [--no-collect]` | End an agent, harvesting it first unless `--no-collect`. |
| `/pao mode <agent> [ask\|auto\|skip\|plan]` | Show or set an agent's permission mode. |
| `/pao allow\|always\|deny <question>` | Answer your agent's gate question on your permission channel. The question's buttons do the same. |
| `/pao choose <question> <option>\|leave\|stop` | Answer a menu an agent waits on. |
| `/pao file <agent> <path>` | Get a file from an agent's working directory. |
| `/pao browser <agent>` | Get a short-lived link to an agent's browser view. |
| `/pao stream`, `bind`, `unbind`, `bindings` | Send an agent's output somewhere, and list where it goes. |
| `/pao view <agent> pause\|resume` | Hold or release an agent's output. |

Two more are not `/pao` commands: `/register <secret>` answers an invitation, and `/claim <token>` makes a conversation a channel defined in the UI, or gives a channel the owner the UI named ([channels.md](channels.md), "Claiming a channel").
