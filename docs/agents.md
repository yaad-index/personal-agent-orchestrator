# Agents and profiles

An agent is a backend, such as Claude Code, running in a tmux session that pao drives. Every agent is started from a profile: from the **Agents** page, a task, a channel, the CLI (`pao spawn`) or pao's MCP tool. There is one kind of agent. A *one-off* is the agent pao starts to work one task, and it differs only in having end only. This page is how profiles are written and agents started. What an agent may do is in [permissions.md](permissions.md), and what it carries in [tags.md](tags.md).

## Profiles and agents

A profile is a file in `profiles_dir`, named by its file. It holds how to run a backend: the backend, its start-up command and model, the ready pattern, the transcript format, the tools turned off, the inherited environment, egress, a default account and where a new agent's working directory comes from. It is never an agent (ADR-0065): a profile that sets anything of one agent's own, a `name`, `tags`, a `workdir` path, a `user` or a `mode`, is refused. pao checks the backend settings and a trial launch together. Run `pao config check` before restarting. Fix any errors it reports, including unknown placeholders, missing accounts or invalid workdir sources.

```yaml
# profiles/claude-code-sonnet.yaml
backend: claude-code
inherit: []
startup:
  command: claude --model sonnet
  ready_timeout: 60s
transcript:
  format: claude-code
```

An agent is an instance of a profile, made when it is started: `pao spawn claude-code-sonnet --name notes --tag home`. What is its own is given then, never written in a file: its name (generated from the profile's if you give none), its tags, its owner, its channel and its mode. Configuration names no agent (ADR-0146).

An operator launch belongs to the node's `owner` unless `--user` names another person. An agent passes its owner to any agent it launches. When pao restores an ownerless record, it saves the node's owner if configured. Otherwise the agent still restores without an owner. Changing the node's owner leaves recorded owners in place.

A registered person who launches an agent owns it. The launch needs at least one requested tag or a registered tag matching the profile name. The person must hold every such tag, and deny rules still apply. See [Control after launch](tags.md#control-after-launch).

pao keeps each agent's record in its state directory, so an agent outlives a pao restart: a live session is taken back, and one whose session is gone is taken back stopped, with its working directory kept, and starts at its next message ([running.md](running.md#what-a-restart-keeps-and-what-it-doesnt)). A change to its mode or tags while it runs is kept in that record. `pao agent stop` and `pao agent start` stop and start it, keeping its working directory; `pao kill` ends it and keeps what its working directory holds as a harvest. A task's one-off is ended only, by its task or by `pao kill`.

pao gives every agent its working directory and its home: neither is chosen by the operator. `pao agent workdir NAME` prints where an agent's working directory is on the node, and **Working directory** on its **Agents** card shows the same. Anything an agent should keep beyond its own run, such as a clone or a data directory, comes in through a tag's mount ([tags.md](tags.md)). pao derives the transcript path from the agent's home and working directory, so leave `transcript.path` out.

Several agents can run on one profile. To vary a profile, copy it under a new name.

An agent is ready once its screen rests at an input prompt, recognized by shape (the harness's input line, not a menu option, with only a short footer below it, and the screen unchanged between two looks), never by banner wording, so a harness update that rewords its banner does not stop an agent from registering ready. `ready_pattern` is optional and only an extra way to count as ready; an agent whose record still carries an old one keeps working when the harness changes.

A profile can also say how its backend gets past a question it stops at while it starts, where no one is at the terminal to answer. pao answers the questions its adapter knows by itself, such as Claude Code's whether to trust the working directory. A profile adds the ones its backend asks beyond those. Claude Code's first-run theme picker, for one:

```yaml
prompts:
  - about: choose the theme          # named in the log when it is answered
    match: Choose the text style that looks best with your terminal
    keys: [Enter]                    # the highlighted choice, "Auto (match terminal)"
    tries: 2                         # sent again if the question is still shown a moment later
```

`match` is a regular expression over the agent's screen. `keys` are what answer it, in order: named keys (`Enter`, `Escape`, `Tab`, `Space`, the arrows, `Home`, `End`, `PageUp`, `PageDown`) or single letters and digits, never a line of text. A question is answered only while the agent starts.

A menu no prompt answers is put to you instead, if the profile says how its backend's menus look:

```yaml
blocking: '(?m)^\s*❯ '   # Claude Code marks the highlighted option with ❯
```

While the agent starts, a screen that matches `blocking`, isn't ready and matches no prompt is sent to you on the agent's channels and listed at `GET /v1/prompts`. You see the foot of the screen, quoted as it is, and pao's reading of the menu: each option with the keys that would choose it, worked out from where it sits relative to the highlighted one (`sends: Down Down Enter`), never from what the screen says. Answer with `/pao choose <question> <number>`, `leave` (send nothing; the agent stays not ready) or `stop` (end the agent), or with the buttons. Before sending, pao looks at the screen again: if the menu has changed or its highlight moved, nothing is sent and you're told, and the menu on screen now is asked about next. A question nobody answers expires when the agent's ready timeout runs out.

The same holds once the agent is running. An agent that has gone quiet, with no message to it and no line in its transcript for 30 seconds, has its screen looked at every 5 seconds. If it matches `blocking` and pao can read one menu from it, you're asked the same way. A menu is asked about once while it stays on screen, and again if it goes and comes back. While running, a screen pao can't read a menu from isn't asked about, since the agent's own input line is the likelier match. Claude Code draws that line as `❯` and a no-break space, so the pattern above doesn't match it. Nor is a menu with the agent's `ready_pattern` matching below it: the agent has gone on past it, so it's a menu already answered that is still on screen. Choosing `stop` there stops the agent, as `pao agent stop` would.

The screen is the agent's own output and can be made to look like a menu. That's why pao only shows it and never answers it by itself, and why the keys it sends are only arrows and Enter.

### Running a Codex agent

See [Set up a Codex agent](codex.md) for a complete walkthrough. Install Codex on the node's PATH. A Codex profile names a ChatGPT subscription account and sets `share_login`, so every Codex agent signs in with the account's shared login. It runs confined, and Codex's own memories are refused. `pao config check` says what a Codex profile is missing. Read the [supported tool exclusions](multi-runtime.md#exclude-codex-tools) before changing one, and see [running both backends](multi-runtime.md) for a complete example.

When upgrading a node with legacy hook commands that omit the backend name, restart those agents. With two registered backends pao rejects unnamed hook requests.

## Compacting an agent

An agent's context fills until its backend compacts it on its own, at the moment the window is full, perhaps mid-work and with nothing written down first. pao can do it earlier, when the agent is idle, after asking it to write out what it will need (ADR-0069). The profile says how its backend is compacted and how its context is read:

```yaml
# in a profile
compact:
  reader: claude-code   # reads the transcript pao already follows
  window: 200000        # the context size in tokens, for the model and tier this profile runs
  command: /compact     # what pao types into the session
```

The window is not read from the backend, so set it to what the profile's model and account really have. A wrong window misreads the usage by the same factor. Claude Code counts the most recent assistant turn's input, cache-creation and cache-read tokens. For Codex set `reader: codex` and keep `command: /compact`. Codex reports the last model request's total tokens. A tool call can produce a reading before the turn ends.

Each profile whose agents should be compacted carries a policy:

```yaml
# at a profile's top level
compact_policy:
  ok: 60      # % of the window: from here, compacting an idle agent is welcome
  must: 85    # % of the window: compacting is due, idle or not
  prep: Write what you are doing and what you need next to NOTES.md.
```

`ok` must be below `must`, and `must` at most 100. `prep` is optional. An agent whose profile has no policy is never compacted by pao. A policy in a profile with no `compact` is refused when it is loaded.

pao reads the usage at each assistant turn. From `ok` up, it compacts the agent once it is idle: its last turn has ended and nothing has reached it or come from it for a minute. At `must`, it compacts whether or not the agent is idle. Either way it waits while a gate question or a menu question about the agent is open, or its screen matches `blocking`, since what it typed would land there.

A compaction goes in a fixed order:
1. If there is a `prep`, pao sends it as its own labelled notice, as it sends a task notice, and waits up to 10 minutes for that turn to end. If the turn hasn't ended by then, an ok-zone compaction is dropped until the next idle moment, and a must-limit one goes on.
2. pao types `command`. Until the backend records its compaction, or the usage falls below `ok`, messages to the agent are held and delivered afterwards, in order.

Before each thing it sends, pao checks again for open questions and a blocked screen, and sends nothing if either is there.

When a compaction completes and usage is still at or above `ok`, pao waits for the token count to change before issuing another command.

Each compaction is a line in the node's log and in the agent's output at the log level, marked `(pao): ` as pao's words rather than the agent's, with what started it, whether a prep turn ran, and the usage before and after. A compaction not seen within 5 minutes is told to you once, and the agent is not tried again until its usage moves, so a backend that doesn't compact is not sent the command over and over.

Set `must` below the point where the backend compacts on its own, or it never fires. The command and the prompt only ever come from these files, never from the agent or its screen.

A node whose `profiles_dir` still holds a profile written the old way, an agent and its profile in one file, refuses to start and names what the file sets of an agent's own. Remove those settings and start the agent from the profile. Run `pao config check` with the new version before starting the node.

## Agents in the UI

To start an agent, expand **Start an agent** on the **Agents** page and choose a profile, its tags, a name and a channel.

On **Agents**, **Kept working directories** lists directories that remain after an agent ends. **Harvest failed or incomplete** means pao created no harvest or the harvest may be missing files. **Removal failed** means pao could not delete the directory. Save any files you need before choosing **End without collect**. **End and harvest** creates a fresh harvest even if an earlier one completed, so it captures changes made since then. If you move a directory away by hand, its sibling marker `.kept-<name>` may remain. pao clears it when it provisions a new working directory for that name. The operator’s `/temp/left` response identifies these entries by `reason` (`kept-harvest-incomplete` or `kept-removal-failed`). **Left by a restart** lists the other entries.

The **Agents** page and `GET /v1/node` report each agent's activity. A running agent starts **active**. Without a delivered message it becomes **unused** after `temp.unused_after` (10 minutes by default), even if it writes output. Once it receives a message, it becomes **idle** after `temp.idle_after` (30 minutes by default) without a delivery or output. Either event makes an idle agent active again. A stopped agent always shows **stopped**.

The `flag` field gives this status. `last_activity` records the latest delivery or output, using startup as the initial time when a running agent has no recorded activity. A stopped agent with no recorded activity has no timestamp. For a session taken back after pao restarts, prior deliveries are unknown: it can become idle based on the last transcript write, or the time pao took it back if no write is available, and it never shows unused. These flags never probe or stop an agent.

The **Profiles** page lists every profile file with its backend, model, account and any error. Open a valid profile and choose **Start with this profile** to start an agent. Edit the YAML file to change future launches. Running agents keep their settings.

## Moving from agent files

Agent files are withdrawn (ADR-0146). A node that still sets `agents_dir`, or has a `.yaml` file in the `agents/` directory beside `pao.yaml`, does not load. `pao config check`, `pao run` and `pao reload` refuse it, naming each file and setting to remove:

```
agent files are withdrawn: every agent is started from a profile, from the Agents page, a task, a channel, the CLI or pao's MCP (ADR-0146)
```

Nothing is read from those files, converted or started. To move a node:

1. Note what each agent file set: its profile, name, user and tags.
2. Remove `agents_dir` from `pao.yaml` and the files from `agents/`, and run `pao config check`.
3. Start each agent you still need from its profile, giving at launch what its file held: `pao spawn <profile> --name <name> --tag <tag> --user <person>`, or **Start an agent** on the **Agents** page.

What else an agent file gave:

| It set | Now |
| --- | --- |
| `name`, `user`, `tags` | Given at launch, and kept in the agent's record. |
| `mode`, and mode or tag changes written back to the file | Given at launch (`--mode`) or set while it runs (`pao agent mode`, `pao agent tags`); kept in the agent's record. |
| `workdir`, an assigned home and its caches | pao provisions every agent's working directory and home. Bring what an agent keeps in through a tag's mount ([tags.md](tags.md)). |
| `log_channel`, `/pao log pause` and `resume` | Withdrawn. Bind the agent's output to a channel with its stream or a standing binding. |
| `unconfined` | Withdrawn. Every agent is sandboxed, and a node that cannot sandbox starts no agent and says why. |
| `compact_policy`, `budget`, `levels`, `message_prefix`, `account` | Set them on the profile the agent starts from. |
| Operator grants seeded from agent files | Not seeded. You reach an agent you launched while it exists; grant anything more with `pao access grant`. |

The configuration names no agent anywhere else either:
- **Standing bindings.** A `bindings:` list in `pao.yaml` is refused. Bind a running agent's output with `/pao bind` in chat, `pao bindings add` or `pao stream`, or from the UI.
- **A person's routes.** A `people/<name>/routes.yaml` holding `bindings`, `streams` or `defaults` is refused. Set a channel's agent with `pao channel default` or from the UI, and bindings and streams as above. pao keeps what is set while it runs; one whose agent is gone is dropped when pao next starts.
- **Automatic resume.** `auto_restart.agents` is refused. Switch it per profile with `auto_restart.profiles` ([running.md](running.md#automatically-resume-stale-agents)).

## Turning an agent's own tools off

A backend ships tools of its own. Some don't fit an agent that people talk to through a chat. Claude Code's multiple-choice question (`AskUserQuestion`) and plan mode (`EnterPlanMode`, `ExitPlanMode`) open a dialog in the agent's terminal and wait there for an answer. A chat can't give that answer, so the agent waits for good.

Turn tools off for every agent in `pao.yaml`:

```yaml
profile_defaults:
  tools:
    disable: [AskUserQuestion, EnterPlanMode, ExitPlanMode]
```

This default suits Claude Code agents reached through a chat. Backend restrictions still apply when this block is absent.

`tools` takes one of three forms (ADR-0119):

| Form | What the agent gets |
| --- | --- |
| `disable: [names]` | Every built-in tool but these. |
| `disable: all` | None of the built-in tools. |
| `keep: [names]` | Only these built-in tools. |

`keep` and `disable` together are refused. With none set, every tool is on. These forms cover only the backend's own built-in tools. The tools pao gives an agent through its tags are granted separately, and no form takes them away.

A profile can give its own form. That form replaces the default; it isn't added to it:

```yaml
# profiles/notes.yaml
tools:
  disable: [AskUserQuestion, EnterPlanMode, ExitPlanMode, Bash]
```

```yaml
# profiles/reader.yaml
tools:
  keep: [Read, Grep, Glob]
```

An empty list (`disable: []`) gives that agent every tool back. Tools are named as the backend names them. With Claude Code:

- A `disable` entry may be a permission rule for a tool, such as `Bash(rm *)`, as Claude Code's own deny rules are. It turns that much of the tool off.
- A turned-off tool is removed from the agent's tool list, and nothing the agent's own settings say can give it back.
- `keep` and `disable: all` start Claude Code with only the tools left on, through its `--tools` option. pao sets that option itself, so a profile's `startup.command` can't.

Each backend lists the built-in tools it has, as of a version of that backend. A name not on its list is refused when pao loads the configuration, so a misspelt name is caught there. A tool added in a newer version of the backend needs pao to list it first; the error says which version the list is from.

Some built-in tools are how an agent reaches pao's own tools: with Claude Code, `ToolSearch`, which loads them on demand. No form turns those off. `pao config check` notes each profile whose form would have, and says which tools it kept on.

The Agents page shows each agent's built-in tools under **Built-in tools**: how many are on, which form turned the rest off, and whether that form is the profile's or the node's default. Opened, it lists the tools on, those turned off, any deny rules, and the tools kept on for pao. The launch form shows the same for the profile chosen, before anything starts. Both are read-only: change the form in the profile or `profile_defaults`.

A backend that can't turn its tools off refuses a profile that asks it to, whether the form comes from the profile or from `profile_defaults`. So does a backend that can't turn off a tool the form would: Codex can't turn off `apply_patch`, so a Codex profile must keep it. pao says so when it loads the configuration.

## Profiles

Place a trusted YAML file directly in `profiles_dir`. Its filename without `.yaml` is the profile name. A profile is a provider, a model and an account: how to start that backend, and nothing about the work. The work is carried by tags and skills (#914). One profile serves every set of grants.

```yaml
# profiles/claude-opus.yaml
backend: claude-code
model: opus
account: personal
instructions: CLAUDE.md
startup:
  command: claude --model {model} --allowed-tools {tools}
  ready_pattern: 'for shortcuts'
  ready_timeout: 60s
transcript:
  format: claude-code
launch_tools: [Bash, Read]
workdir:
  files:
    CLAUDE.md: ""
```

A former workflow is a tag, with a skill for its instructions:

```yaml
# pao.yaml
skills: /srv/skills
tags:
  researcher:
    launch_tools: [Grep, Glob]
    skills: [researcher]
```

```yaml
# /srv/skills/index.yaml
skills:
  - name: researcher
    file: researcher.md
    description: Summarize supplied reports and cite sources; read before any report task.
```

A [skill file](tags.md#skills) can use `${mount:reports}` to refer to the absolute path of a mount at `reports`, even after the agent changes directory.

Run `pao spawn claude-opus --tag researcher --tag reports --tag archive`. Chat accepts `/pao spawn claude-opus --tag researcher`. The local API accepts `{"profile":"claude-opus","tags":["researcher"]}` at `POST /v1/temp`. The `spawn_agent` tool accepts the same fields. Browse available names with `list_profiles` or `GET /v1/launch-profiles`.

Each requested tag must be in the node's tags registry and within the caller's authority. The agent also carries a tag of the profile's name, here `claude-opus`, so a task can select a model by tag; see [launch tools and sandbox](tags.md#launch-tools-and-sandbox). A running agent is routed a task by its tags, never by its profile: the profile only picks what a one-off starts. Ownership is recorded separately. A profile cannot select another profile or accept runtime overrides from a task. Add `account`, `share_login`, `inherit`, `levels`, `budget`, `message_prefix` and `compact_policy` directly to the profile when needed. Shared login retains the backend and account restrictions described in [the Codex guide](codex.md).

Startup placeholders `{name}`, `{workdir}`, `{model}` and `{tools}` expand as shell-quoted arguments. Use `launch_tools` for the comma-separated tool list (a sequence in `tools` also sets it); the tags of a launch add to it. The `tools.keep` and `tools.disable` forms control the backend's built-in tools. A `transcript.path` uses the same substitutions without shell quoting. Omit it for backend discovery.

Choose `workdir.files` with relative paths, or `workdir.git` with a URL and optional ref and directory. Without a source, each launch gets an empty private directory. Give a different source its own profile.

**Moving a former-workflow profile.** `pao config migrate-workflows <config>` plans, and with `--apply` does, the reduction of each profile that carries instructions text, tools beyond `Bash` and `Read`, or a sandbox mode: its instructions become a skill, its extra tools and sandbox a tag, and the profile a basic one shared with every other of the same backend, model and account. Triggers and tasks still to run are pointed at the basic profile with the tag added. See the [command](cli.md#reducing-profiles-to-provider-model-pairs). Mounts were never on a profile: they stay on tags.


### Continuing a harvest

Use `pao harvests list --profile researcher` to inspect the lineage. Run `pao spawn researcher --tag reports --seed latest` to continue its newest complete, readable local harvest. Use a harvest ID in place of `latest` to pin a specific run. Only files carry over. The selected profile supplies the runtime, and the launch tags replace all prior tags.

**Indexing older harvests.** Use the [profile migration](cli.md#migrating-legacy-launches) to associate known historical origins with their destination profiles. An operator can still seed from a complete, readable harvest by ID even if its origin is unknown.

A launch from a profile can continue a harvest of it, instead of starting from the profile's source (ADR-0089). The harvest becomes the new agent's working directory, as the last run left it, `.git` included, and pao writes a block into the agent's instructions file saying which harvest it continues, of which agent, and from when.
- **Choosing it:** `pao spawn <profile> --tag <tag> --seed <harvest>`, or `--seed latest` for the newest complete harvest of the profile; `/pao spawn <profile> [name] --seed <harvest|latest>` in chat; `seed` on the `spawn_agent` tool. On the Agents page, **Starts from** lists the profile's harvests, newest first, with the latest complete one chosen and a fresh directory one choice away. Without a seed, a launch starts fresh, as before.
- **Which harvests qualify?** The recorded `profile` determines lineage. Only when both the profile and historical origin are absent or empty does pao use the generated agent name (`<profile>-` followed by six hex digits). `pao harvests list --profile <name>` shows the matching harvests you may read.
- **Any harvest, for the operator:** the operator may seed a launch from any harvest it may read, of another profile or of none (ADR-0096). **Launch from this** on a harvest's page opens the Agents page's launch form with that harvest chosen; you pick the profile, tags, name and channel. The profile sets the runtime and account. The harvest supplies only files. Those files come with whatever they hold, a `.env` or a token a run left included, so choosing a profile for another profile's harvest is choosing what may read them. The note in the agent's instructions file says which profile the harvest was a run of, or that it records none.
- **What's refused:** a harvest only in part; one the launcher may not read, which is not found; and, for an agent's launch, one not of its profile's lineage. So is a seed for a profile with no `instructions` file, since the agent couldn't be told.
- **What isn't made:** the profile's git clone or pushed files. A git working directory can still pull; a change to a profile's pushed files reaches the next fresh launch.
- **What it records:** the harvest the new agent leaves names the one it was seeded from, and one from a fresh launch says so.
- **A changed harvest:** a seed restores a harvest as it stands, with the operator's changes. The note in the agent's instructions file then says it was changed since its run, when it was last changed, and which files were added and deleted.

An agent may seed its own launch, with a harvest it may read; the gate is shown which. A task's one-off always starts fresh.

### Checking out a ref

A launch from a profile with a `git:` source can check out another ref of that repository in place of the profile's own `ref`, for example a pull request's head to review it. The ref can be:
- a branch or a tag;
- a commit;
- any ref the remote serves, such as `pull/<n>/head`, which also covers a pull request from a fork.

pao fetches that ref alone, shallow, into an empty repository, and checks it out detached. The repository is still the profile's; only the ref is the launch's.

A profile's `git:` can also set `dir:`, the directory inside the working directory the repository goes in, with or without a checkout:

```yaml
workdir:
  git:
    url: https://example.com/acme/app.git
    dir: repo        # the clone is <workdir>/repo; the top is the agent's own
```

The working directory's top then holds only the agent's own files, the instructions file pao writes among them, apart from the repository's own. A checkout needs one. A `dir` must be a clean path inside the working directory, and none of its parts may be hidden (`.pao`, `.git`, `.claude`).
- **Choosing it:** `pao spawn <profile> --checkout pull/7/head`, or `checkout` in the spawn request. On a task it is an attachment: `pao tasks create --profile <profile> --tag <tag> --checkout pull/7/head`, `attachments.checkout` in the API, or `checkout` on `create_task`.
- **A task with a checkout** runs only on a one-off started for it, never on a running agent, since a running agent's working directory isn't at that ref. Only a profile with a git source can start one. Where none can, the task waits and its log says why.
- **What's refused:**
  - a checkout that isn't a plain ref: one that starts with `-`, or holds `:`, `+`, `..`, `^`, `~`, `*` or a space;
  - a checkout with a seed, since the seed replaces the source;
  - a checkout for a profile with no git source, or one that sets no `dir`, since a checkout is routinely someone else's change and never lands over the working directory's own files.
- **What it records:** the agent's record and its harvest name the ref it checked out. The end of a task's one-off still harvests it, as for any one-off. For a review that is small, and the review itself is on the code host.
- **Who may:** whoever may launch from the profile, or create the task; the gate is shown an agent's checkout. A ref of a private repository is fetched with the same access the profile's clone has.
