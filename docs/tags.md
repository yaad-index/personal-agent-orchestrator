# Tags

A tag is how pao gives an agent anything: tools, skills, folders, a memory folder, hosts to reach, danger groups and a mode. An agent carries tags, and a person holds them. This page is what a tag carries and who may put one on an agent, and how the servers a tag's tools come from are set up.

## Who can give and receive tags

For tag assignment, the configured node owner and anyone with the operator flag in People are admins.
An admin holds every tag. Other people hold only the tags listed in their person record.
An admin can give an ordinary tag to any agent, even if its owner does not hold it.

Tags with `node: admin`, `node: root` or a node log hook require an admin owner. Set
`admin_only: true` on any other tag to apply the same restriction. The Tags
page marks these tags **admin-only**. Even an admin cannot give one to an
agent owned by a non-admin. This applies at launch (including the profile tag
and task one-offs), when changing an agent’s tags, and to task tags.

These checks run only on entry. Changing a tag definition or removing the
operator flag does not revoke tags on running agents. Restoring an agent
after restart also skips this check. A tag change checks the entire resulting
set, so remove any newly restricted tags in the same change or beforehand.

Admins define tags. In chat a person sees only their own tags
and agents, even when they are an admin. Only the admin UI lists all
agents without a tag or grant and lets an admin launch for someone else.
A person can launch for themselves. Profiles with a registered tag are
offered only to people who hold it. Typing an unheld tag is refused.

A person can launch only if the request or the registered profile supplies
at least one tag. They must hold all those tags and pass the deny rules.
For access to agents and tools, removing the operator flag limits even the
node owner to eligible tags on their record. The owner can still launch agents
and create tasks with any tag, including admin-only tags.

### Control after launch

While you hold an eligible tag on an agent you own, you can message it,
watch it, use its browser, start, stop, restart or kill it, and collect
its files when stopped. This applies even if someone else launched it
for you. Losing the last eligible tag ends control. To watch in chat,
run `/pao stream <agent>` on a channel you own. Watching in the user
UI is planned for #1122. People have no node login or terminal access.

Use `/pao mode` to change your agent's mode. Answer its gate questions
on your permission channel with `/pao allow`, `/pao always` or
`/pao deny`. A remembered answer follows your account and the agent
name. If you reuse the name, the new agent inherits those approvals.
The node-wide approval list and its forget action exclude personal
answers ([#1148](https://github.com/yaad-index/personal-agent-orchestrator/issues/1148)).

If an admin removes the last eligible tag, you lose
control immediately, including the ability to stop your agent.

You can still read any harvest that records you as the owner, even
after losing all tags. Only the operator can read a harvest without a
recorded owner. See [chat commands](cli.md#chat-commands).

## Tags: what each tool belongs to

A tag is a bundle of capability, defined once in `pao.yaml` (ADR-0065): the tools it carries, and the danger groups that come with them (ADR-0114).

```yaml
mcp_upstreams:
  - name: ha
    command: [ha-mcp]
    tools:
      HassTurnOn: {}
      HassTurnOff: {}
      GetLiveContext: {risk: read}

tags:
  ha:
    admin_only: true  # Optional. Both node: admin and node: root imply this.
    tools: [ha__HassTurnOn, ha__HassTurnOff, ha__GetLiveContext]
    groups:
      fridge:
        level: red
        description: Turns the fridge off; what is in it spoils.
        matches:
          - {tool: ha__HassTurnOff, match: 'fridge|kitchen plug'}
  lights:
    tools: [ha__HassTurnOn]
```

- **An agent reaches a tool by carrying a tag** whose bundle lists it, by the tool's pao-side name `<server>__<tool>`, or `exec` for pao's exec tool. No grant gives an agent a tool; `pao access grant agent:… --tool-tag …` is refused, and says which tag to put on the agent instead. What an agent carries depends on the agent:
  - an agent: exactly the tags supplied when it was started, and any changed since;
  - a one-off: while it works its task, its task's tags, every one of which the task's owner held when it was started (ADR-0068). Before it has a task, and once the task is no longer its, it carries nothing.

  To change the tags of an agent while it runs, use `pao agent tags <name> --add <tag> --remove <tag>` (ADR-0068). The change applies from the agent's next call, without a restart:
  - it is kept in the agent's record, so a pao restart keeps it;
  - a task the agent is working that needs a tag it lost is paused, and the operator and the task's owner are told; the agent is told to stop and the task is taken back from it, ready for `pao tasks resume`;
  - a change to the folders the agent's tags mount waits for its next restart, and the command says so, one line per folder ([mount changes and cleanup](#mount-changes-and-cleanup));
  - only the operator's command line and API change tags, and no agent changes its own.

  A person carries tags too, kept on their record and changed the same way: `pao identity tags <user> --add <tag> --remove <tag>`.
- **Who may put a tag on an agent** is the same for every tag, an owner tag such as `alice` as much as one that carries tools, since a tag on an agent decides which tasks it is given and which grants reach it:
  - the operator, at launch or with `pao agent tags`;
  - a spawner, which may give an agent only tags it *holds*, each on its own (ADR-0068). The operator holds every tag. An agent holds a tag only when it both carries the tag and has a grant of its own reaching agents that carry it. Carrying alone never counts, so an agent tagged `alice` cannot start a child tagged `alice` without such a grant. A grant alone never counts either, so an agent gives only tags it has;
  - a one-off takes its task's tags, each of which the task's owner holds.

  No one else may, and never the agent itself.
- **A person reaches tools through held tags.** Give a person a tag with `pao identity tags <user> --add <tag>`. Sharing a tag gives no access to another person's agents. People can call the tools the tag lists. For search alone, list `notes__search` and leave out `notes__write`. Review the entire bundle first. Their agents can carry everything it gives.

  **Upgrading person grants.** A person grant in `access.yaml` prevents startup and reload. Remove those rows manually. Importing legacy grants skips person entries and logs why. When the node opens an older `grants.json` containing person grants it saves the original as `grants.json.v<version>.before-person-tags` beside it and removes those entries once. If the backup fails, startup stops. Review the saved names and scopes and assign suitable tags explicitly. Existing identity tags now give reach, so review those before upgrading too. The separate operator subject still uses grants.
- **A tag with an `exec` block** carries the `exec` tool, and reaches the hosts its block names ([commands.md](commands.md)). Another tag may list `exec` too, which offers the tool and reaches no host: hosts come only from the `exec` blocks of the tags a subject carries.
- **A tag's rules** are deny or ask only, never allow: the tools are the capability, and a rule only narrows it. A rule must name one of the tag's own tools. It binds that tool for every caller, the operator too, whichever tag gave them the tool. Rules join `policy.json`'s at start and are never written into it.
- **A task-admin tag** has `task_admin: true` in its bundle (ADR-0071). An agent carrying it sees the tasks you may see and may cancel them; see [tasks.md](tasks.md#an-agent-that-looks-after-tasks).
- **A node tag** has `node: admin` or `node: root` in its bundle (ADR-0137); see [Tags that manage the node](#tags-that-manage-the-node).
- **The registry alone defines a tag** (ADR-0136). A tag an agent or a trigger names is not defined by naming it: it needs an entry under `tags:`, an empty one (`alice: {}`) where it carries nothing. pao refuses a tag with no entry, naming it (`undefined tag "reprots" in node configuration`), when you spawn an agent, create a task, promote a draft, or make or change a trigger, and again when a trigger fires and when a task is dispatched, so a tag removed since is caught then. A queued task waits with a diagnostic if its tag disappears.
- **Names:** a tag may not reuse an agent's name.
- **Upgrading older grants:** If startup reports that a tag would confer new tools, review each affected agent and profile. Complete the conversion with pao 0.22.0 before upgrading. Keep the resulting `tags-0065` marker in the state directory. A node with nothing to convert creates its own marker.
- **Per-tool tags:** Move each upstream tool’s `tags:` entries into bundles that list the tool.

A tag's groups are danger groups like the node's ([permissions.md](permissions.md#an-agents-permission-mode)), naming the tag's own tools by their pao-side names, and programs. A group binds what it names for every caller, whichever tag gives the tool, and its name is the tag's own: `power` on a tag is a group of its own, and never stands for the node's or pao's `power`. So a tag only ever raises a level.

A tag no longer holds deny and ask rules. A configuration that still gives a tag a `policy:` is refused at start. Replace those rules with red danger groups to ask in every mode. To refuse a call outright, put a deny rule in the node's policy file ([tasks.md](tasks.md), "Running unattended").

Use [`pao reload`](running.md#reloading-the-configuration) after editing the tag registry. Settings read on each call take effect on the next call. Mounts and other launch settings take effect the next time the agent starts.

### An MCP server

A tag's tools come from the MCP servers named under `mcp_upstreams`. pao connects to each server itself, and an agent reaches its tools only through pao:

```yaml
mcp_upstreams:
  - name: notes                      # tools are offered as notes__<tool>
    url: http://notes.lan:8080/mcp   # a streamable HTTP server
    credential_env: PAO_NOTES_TOKEN  # optional: the bearer token pao presents
    tools:
      search: {risk: read}
      write_note: {}
  - name: files
    command: [files-mcp, --root, /srv/files]   # a local server pao starts
    secret: files-key                # optional: one of the node's secrets
    secret_env: FILES_KEY            # the variable the local server reads it from
    tools:
      list: {risk: read}
```

- **`name`** begins every pao-side name of its tools, `<name>__<tool>`, so it holds no underscore.
- **`url` or `command`**, never both. A local server is pao's own process, never an agent's, and is given only `PATH`, `HOME` and `LANG` from pao's environment, with its secret where `secret_env` says.
- **Its credential** is one of: `credential_env`, a bearer token from pao's environment; `secret`, one of the node's secrets, sent to an HTTP server as `Authorization: Bearer <secret>` or as is in the header `header` names, or to a local server in `secret_env`; or `oauth` (below). A secret a server names is that server's alone. No agent is given the credential.
- **`tools`** lists what pao offers, by the server's own names. A tool the server has and the list leaves out is not offered. `risk: read` makes a tool green; any other tool of a server is yellow, unless a danger group says otherwise ([permissions.md](permissions.md#an-agents-permission-mode)).

### Reserving MCP credentials for node-root

Only the operator can edit the top-level `mcp_bindable` setting in `pao.yaml` (ADR-0138 point 3). List the names of existing node secrets and daemon environment variables eligible for binding to URL servers. Keep credential values out of the configuration.

```yaml
secrets:
  - name: notes-key
    file: /run/credentials/notes-key

mcp_bindable:
  secrets: [notes-key]
  credential_env: [PAO_SEARCH_TOKEN]
```

This reserves `notes-key` for MCP even before a server uses it. No task can name it. Choose a dedicated secret without tags or injection and a dedicated environment variable. The node removes marked variables from the environment before agents start. A binding can belong to only one server. Marking a credential does not install a server or give an agent its value.

Add or remove a name by hand and restart the node. Removing a mark withdraws permission for new agent bindings. It leaves existing server configuration in place. An unmarked secret with no other reservation becomes available to tasks again. To change the source of a marked secret, edit it as the operator. Agent edits cannot replace the marked entry.

Servers configured directly by the operator need no marks. The marks define which credentials a node-root agent may bind ([Managing proxied MCP servers from an agent](#managing-proxied-mcp-servers-from-an-agent)).

### A code host's server under a person's identity

A code host's MCP server, such as GitHub's `github-mcp-server`, acts as whoever its token belongs to. When that is a person, a review it posts is theirs, and an approval from it counts as their approval wherever a pull request needs one. So an agent that reviews through it must post comments only, and never merge unasked.

Tags alone can't hold that line. Approving and commenting are the same tool, `pull_request_review_write`, told apart only by its `event` argument. A deny rule on that argument in the node's policy file, `policy.json` in the state directory, refuses it outright, and a tag's red group asks you about it every time:

```yaml
secrets:
  - name: review-token
    env: PAO_SECRET_REVIEW

mcp_upstreams:
  - name: github
    command: [github-mcp-server, stdio, --toolsets, pull_requests]
    secret: review-token
    secret_env: GITHUB_PERSONAL_ACCESS_TOKEN
    tools:
      pull_request_read: {risk: read}
      pull_request_review_write: {}
      merge_pull_request: {}

tags:
  reviewer:
    tools: [github__pull_request_read, github__pull_request_review_write]
    groups:
      housekeeping:
        level: red
        description: Deletes a pending review, or resolves or reopens a thread, as the token's owner.
        matches:
          - {tool: github__pull_request_review_write, match: '(?i)"method":"(delete_pending|resolve_thread|unresolve_thread)"'}
  merger:
    tools: [github__merge_pull_request]
    groups:
      merge:
        level: red
        description: Merges the pull request into its base branch, as the token's owner.
        tools: [github__merge_pull_request]
```

```json
[
  {"tool": "pao.github__pull_request_review_write", "match": "(?i)\"event\":\"(approve|request_changes)\"", "effect": "deny"}
]
```

- **Duplicate keys** in any argument object, including one inside an array, cause pao to refuse the call before checking rules or forwarding it. Send each key once so pao and the server agree on its value.
- **The deny** is checked first among rules: an operator's answer and a task's standing authorization don't reach past it. It refuses an approval or a change request.
- **The red groups** are asked in every mode, ahead of an "always" answer and a task's standing authorization, for that once alone; one no one answers within `ask_timeout` is refused.
  - `housekeeping` keeps the tool to posting a review unless you say otherwise: deleting a pending review, and resolving or unresolving a thread, are asked. It lists the methods it names, so a method a later version of the server adds is not named. Check the tool's methods when you upgrade the server.
  - `merge` puts every merge to you, even for a task under standing authorization.
- **Each match** reads the call's input as pao reads it, with keys sorted, escapes decoded and no spaces, so an escaped or reordered spelling is the same call. `(?i)` catches a lower-case value or key too.
- **A comment**, or a review left pending with no event, is neither's. It goes through the gate as any write does. A task's standing authorization covers a tool, never one argument of it, so for a reviewer's task it covers every call of the tool the deny and the groups leave.
- **Every rule and group** binds its tool for every caller, whichever tag gives it.
- **The token:** give the server a fine-grained token scoped to the repositories it reviews. The server filters its tools by a token's scopes only for a classic token, so it is not confirmed that a fine-grained token covers every tool you offer. Check each one works when you set it up.

### A server whose credential is an OAuth refresh token

Some servers take only an OAuth 2.0 access token, which the provider makes valid for an hour or so. Give such a server an `oauth` credential and pao renews the access token itself (ADR-0102):

```yaml
secrets:
  - name: events-client
    file: secrets/events-client      # the OAuth client's secret
  - name: events-refresh
    file: secrets/events-refresh     # an empty file; pao writes it

mcp_upstreams:
  - name: events
    url: https://mcp.provider.example/mcp
    oauth:
      auth_url: https://accounts.provider.example/auth
      token_url: https://oauth.provider.example/token
      client_id: 123-abc.apps.provider.example
      client_secret: events-client
      refresh_token: events-refresh
      scopes: [events.readonly, events]
    tools:
      list_events: {risk: read}
      create_event: {risk: private}
```

- **Authorize once**, as pao's user, from the command line: `pao upstream authorize pao.yaml events`. Open the printed link in your own browser and sign in as the account the server should act as. The browser then lands on `http://localhost:8976/callback?…`, which may not load: paste that address back. pao checks it, gets a refresh token, and writes it to the refresh token's file, readable by pao's user alone. It never prints the token. Register that address as the client's redirect URI at the provider, or set `redirect_url` to another loopback address.
- **pao then gets an access token** with the refresh token whenever it has none, or one about to expire. It keeps the access token in memory and presents it as `Authorization: Bearer` to the server's origin alone. The client secret and the refresh token go only to the token endpoint, and a redirect from it is not followed.
- **A provider that replaces the refresh token** gets the new one written to the file before pao uses the access token. If the file can't be written, the call fails.
- **A refused refresh token** (revoked, expired, or a provider limit) fails the call with the provider's error code and a reminder to authorize again. pao asks once per connection, not in a loop. Authorize again, then restart pao if it was already connected.
- **The refresh token is a file secret**, since pao writes it. The client secret may be a file or an environment variable; `pao upstream authorize` reads an environment variable from its own environment.
- **Ask only for the scopes the offered tools need.** Whoever holds the refresh token and the client secret acts as that account within them until the account's owner revokes access.

### A server that asks the operator to confirm a call

Some servers stop a call that has an effect beyond the account pao acts as, such as inviting someone from outside it or deleting something others share, and send back a form asking a person to confirm it. Name the server's answers for allowing and refusing one call, and pao puts each form to the operator (ADR-0103):

```yaml
mcp_upstreams:
  - name: events
    url: https://mcp.provider.example/mcp
    forms: {allow: ALLOW_ONCE, deny: DENY_ONCE}
    tools:
      delete_event: {risk: destructive}
```

- **Only a server with `forms` is told pao can answer one.** Any other gets no form answered, and a server that requires one refuses such a call.
- **The operator gets a question** like any gate question, at the agent's stderr destinations: `agent "a" has called pao.events__delete_event: {…}`, with the server's message quoted under it. Answer `/pao allow <id>` or `/pao deny <id>`. It is for this once: nothing is remembered, and an answer that would set a standing rule at the provider is never sent. No answer within the gate's `ask_timeout` refuses the call.
- **The agent never sees the form**, only the call's result, or the server's refusal as an error.
- **pao answers only a form that comes back as the call's own answer** (MCP protocol version 2026-07-28), so it knows whose call it is. A form the server sends as a request of its own, one that sends the operator to a web page, one with any field but a choice holding both named answers, or a fourth on one call, is declined.
- **The call's time limit stops while the operator is asked**, and starts again in full after the answer.
- **A call may be asked twice:** once by pao's own gate before it is sent, by the tool's level, and once with the server's form, which can say what pao couldn't know, such as who would be told.

### A server that keeps a session per agent

Some servers keep state for whoever uses them: a browser server keeps cookies, logins and passed bot checks. Mark such a server `per_agent` and each agent gets its own, with nothing to set up per agent beyond the tag (ADR-0100):

```yaml
mcp_upstreams:
  - name: browser
    url: http://browser.internal:8931/mcp
    secret: browser-token
    per_agent: true
    tools:
      browser_navigate: {}
      browser_snapshot: {risk: read}

tags:
  browsing:
    tools: [browser__browser_navigate, browser__browser_snapshot]
```

- **One session per agent.** pao opens a session for each agent that uses the server and names the agent on every request of it, in the `Pao-Agent` header. The value is the agent's *handle*:
  - its name, cut to 46 characters, then `-` and 16 random hex digits, so it always matches `^[a-z0-9][a-z0-9_-]{0,62}$`;
  - kept in `agent-handles.json` in the state directory, so the agent keeps it across restarts;
  - never given to another agent. An agent created later under a name used before gets new random digits, so it never sees what the old one left.

  The handle comes from the agent pao authenticated, never from anything the agent sends.
- **Only agents use it.** The operator is no agent, so a call from the operator to a per-agent server's tool is refused. The server's tools are listed through the first agent that asks.
- **A stopped agent** has its session closed. The server keeps its state, and the agent finds it again when it next starts.
- **A removed agent** has its state dropped. pao sends `DELETE` to the server's URL, with the agent's handle in `Pao-Agent`, `Pao-Retire: 1` and the credential. A `2xx` answer, or a `404` for an agent the server keeps nothing for, counts as done. pao sends it:
  - when an agent's record is dropped;
  - at start, for every agent with a handle that the node no longer has.

  A server that does not confirm is asked again every ten minutes, and at each start. The handle is not given to anyone meanwhile, so the wait is safe.
- **Only pao may reach the server**, because the handle is pao's word and whoever can reach the server can name any agent. pao refuses `per_agent` on a server that has neither of these:
  - a credential pao holds (`secret`, `credential_env` or `oauth`);
  - a URL on this host's loopback. Run no agent on that host: pao can't check it.

  A server reached over the network with only the credential is allowed, but is the weaker setup: a leaked credential reaches every agent's state. Also restrict the server's port to pao's host with a firewall. That alone doesn't count as the protection, since it can't tell pao from an agent on the same host.
- **What the server must do:**
  - check the handle against the pattern above, and refuse any other value;
  - keep each handle's state apart;
  - drop a handle's state on the retirement request.
- **Not yet:** `per_agent` is for an HTTP server. A local server started with `command` is refused.
- **Seeing an agent's browser.** Mark the server `view: true` as well, if it can show a person an agent's session, as a browser server shows its screen. At most one server is marked. `/pao browser <agent>` then sends you a fresh link to that agent's browser (ADR-0101):
  - pao asks the server with `POST` to `view` beside its URL (for `.../mcp`, `.../view`), with the agent's handle in `Pao-Agent` and the credential. The server answers `{"url": ..., "expires": <unix time>}`. A `404` means it has nothing to show for that agent.
  - The link is the server's. It works for a few minutes, for whoever has it, and pao keeps no copy. Ask again for a new one.
  - Only the operator may ask, and only for an agent of this node that you may address and that has used the server. Each of the other cases gets the same answer.
  - The link goes to your private chat with the bot, also when you ask in a group, with no link preview. The group is told nothing unless the link could not be sent to you, and then it is told that without the link. A link anywhere an agent reads can be opened by that agent until it expires.

## Environment variables

Use `env` on a tag to give each agent carrying it plain configuration at launch.
For example, a helper can read `SERVICE_HOST` directly from its environment.

```yaml
# pao.yaml
tags:
  reports:
    env:
      SERVICE_HOST: reports.example.org
      OUTPUT_FORMAT: "json"
```

pao merges the variables from all launch tags in lexicographic tag name order.
If two tags set the same variable, the last tag in that order wins, regardless
of the order on the agent. For example, `reports` overrides `base`. Changes
take effect at the next start of the agent session.

Use `${mount:<at>}` to name a mount by its `at` (the folder's basename by
default). For example, to share Go caches across development agents:

```yaml
tags:
  development:
    env:
      GOCACHE: ${mount:cache}/go
      GOMODCACHE: ${mount:cache}/gomod
    mounts:
      - folder: /srv/build-cache
        at: cache
        mode: rw
        concurrent: true
```

At launch a confined agent gets the absolute path under its workdir, such as
`/work/agent/cache/go`. An unconfined agent uses `/srv/build-cache/go` directly.
That exception requires every tag mount to be referenced by the merged environment
and explicitly shared for concurrent writes. Memory mounts still require confinement.
A reference in a skill file alone does not qualify a tag mount for an
unconfined start. The environment must reference it too.

pao rejects a name no tag defines at load. Another tag can supply the mount,
but the agent must carry it at launch. Both errors name the variable and mount.
Write `$${mount:` for a literal `${mount:`. No other text is expanded.

An empty string sets an empty value, and `$HOME`
stays literal. Values cannot contain NUL. Use shell variable names such as
`SERVICE_HOST`. pao rejects names beginning with `PAO_`, names reserved by the
egress proxy and names used by any secret's `inject.env`.

Keep credentials out of this map. The agent can read every value directly.
Use a secret with `inject` for a credential that should reach only its allowed
hosts through the proxy.

## Launch tools and sandbox

A profile names a provider, a model and an account, and a tag carries the workflow (#914). Two things a launch used to get from its profile now come from its tags:

```yaml
# pao.yaml
tags:
  review:
    launch_tools: [Grep, Glob]   # added to the profile's launch_tools
    sandbox: read-only           # the backend's sandbox mode, where it has one
    skills: [review]
```

- `launch_tools` are built-in tools of the backend. A launch's tools are its profile's `launch_tools` and those of every tag it carries, each once. A tag only adds: none takes a tool away. They fill the profile's `{tools}` placeholder, so a profile whose startup command has none gets no tool from a tag.
- `sandbox` is the backend's own sandbox mode, written into its startup command in place of the one the profile's has. Codex takes `read-only` and `workspace-write`. Both modes enable the shell within confinement. Only `workspace-write` allows workspace edits. A backend without sandbox support refuses a launch if a tag sets a sandbox. Where several tags set one, the least permissive wins.
- `loopback: true` on any carried tag lets a confined Codex shell bind local listeners for tests. The namespace provides IPv4 and IPv6 loopback alongside the proxy forwards. Unix sockets still follow filesystem permissions. The setting defaults to false and has no effect outside confinement or on outbound access.

Both apply from an agent's next launch.

Every tag a launch names must be in this registry, as before. A launch also carries a tag of its profile's name, which names the model it runs on, so a task can ask for that model by tag. It needs no entry: a tag the registry lacks is empty and grants nothing. Define one under that name to give every launch of the profile something, and ask for it in a task, which is checked against the registry. The caller must hold it, as for any tag the registry defines. Routing matches a running agent by tags alone, never by its profile.

## Tags that require other tags

Some tags are only whole alongside another: a tag whose skill needs a credential, a base skill or a mount that a second tag gives. Such a tag names the tags it requires (#613):

```yaml
# pao.yaml
tags:
  forge:
    mounts: [{folder: /vault/forge, mode: rw}]
  github:
    skills: [github]
    requires: [forge]   # its skill works in forge's mount
```

- Each required tag must be defined in the registry. A tag may not require itself, name one tag twice, or require itself through others (`a` requires `b` requires `a`). pao refuses such a configuration at load, so `remove_tag` refuses to remove a tag another one requires.
- An agent whose tags include one that requires a tag it does not carry is refused at spawn, with the missing pairs named, so no incomplete agent starts. The profile's own tag counts among an agent's tags.
- A change to a running agent's tags (`pao agent tags`) is refused the same way when it would leave such a pair: removing `forge` alone from an agent carrying `github` and `forge` is refused, and its tags stay as they were.
- `pao config check` notes a trigger whose task would start such an agent, as `trigger "<name>" (triggers/<name>.yaml): its task's agent would be refused at spawn: tag "github" requires tag "forge"`. It is a note, not a refusal, while the configuration is edited.
- It is a declaration and a check: pao never adds a required tag for you, and requirements are not followed further. A tag that `github` requires and that itself requires a third tag is checked on its own when it is carried.
- The Tags page and the tag dialog show each tag's requirements and the tags that require it (`requires` and `required_by` in `GET /v1/bundles`).

## Skills

A tag can carry skills: instruction files written for the tools it carries, which its agents read when the work calls for them (ADR-0070). Skills live in a source, a directory on the node with an `index.yaml` at its root:

```yaml
# skills/index.yaml beside pao.yaml
skills:
  - name: lights            # lowercase letters, digits and hyphens
    file: lights.md         # inside the source, a regular file, never a link
    folder: tools/lighting  # optional directory inside the source
    description: Turning lights on and off; read before any light call.
```

A description is one line, at most 300 bytes, with no `<!--` or `-->`. An index that breaks any rule is refused whole.

Keep the node's source in `skills/` beside `pao.yaml` (ADR-0152). A `skills:` path in `pao.yaml` still takes precedence, with relative paths resolved beside that file. A node with no skills can omit the directory.

A bundle's optional `folder` must be a directory below the source. No part of its path may be a link. In confinement the example mounts `skills/tools/lighting` read-only at `lights/` in each carrying agent's working directory. The tag needs only the name. If a tag already mounts there, its mount and mode win and pao warns once. Remove the redundant mount and restart the agent to use the bundle's folder. Gaining or losing a folder takes effect at the next start.

In skill Markdown, use `${mount:<at>}` for an absolute path that works even
after changing directories. For example, a skill named `voice` with a
`folder` can say `Run ${mount:voice}/voice-tts.sh`. Outside confinement
the path points directly into the source folder with normal node permissions.
The same [escaping rules](#environment-variables) apply. Only the delivered
copy changes. If a mount is missing, pao omits that skill and tells the
operator which skill and mount failed. The Skills page shows the last
delivered text while edits await refresh.

```yaml
# pao.yaml
tags:
  ha:
    tools: [ha__HassTurnOn, ha__HassTurnOff]
    skills: [lights]
```

A person may also keep their own, which is looked up first for their agents:

```sh
pao identity skills alice /home/alice/skills   # set it; refused unless its index reads as valid
pao identity skills alice                      # remove it: alice's agents use the node's alone
```

Each skill name a tag carries is looked up for the agent carrying it: in its user's source, and where it isn't there, in the node's. An agent whose user keeps no source uses the node's alone. So a person overrides one of the node's skills by keeping one of the same name, and inherits the rest.

The profile names the file its backend reads as instructions at the start of a session, where an agent's skills are listed:

```yaml
# in a profile
instructions: CLAUDE.md
```

For Codex, use `instructions: AGENTS.md` and [enable gated reads](multi-runtime.md#read-tag-skills) to open the listed files.

An agent whose tags carry skills on a profile with no `instructions` is refused when it is loaded, saved or spawned. `pao config check`, reload and sync check the whole node index, including unused files and folders, and require every tag's skills to appear in it. A broken snapshot is refused and a running node keeps its last accepted configuration. A node starting doesn't refuse an agent for a missing skill or a broken index. It logs each problem and starts. A source is a directory edited outside pao, and a change made while the node was down shouldn't keep it down. A person's override replaces the entire bundle.

Each time an agent starts, before its backend does, pao delivers its skills into its working directory:

- it copies each skill's file to `.pao/skills/<name>` (keeping the file's extension). pao owns that directory: anything else put there is removed, and a copy edited by hand is put back;
- it lists them, in order of name, in a block of the instructions file between two lines it alone writes:

```markdown
<!-- pao:skills:begin -->
<!-- Written by pao from this agent's tags. Edits inside this block are replaced. -->

You have these skills. When a skill's description fits the work at hand, read its file before you start.

- `lights` (.pao/skills/lights.md, lights/): Turning lights on and off; read before any light call.

<!-- pao:skills:end -->
```

The rest of the file is never changed. The first time, the block is added at the end after a blank line, and the file is created if there is none. After that it is replaced where it is, and written only when it would change. An agent whose tags carry no skills has the block, the blank line before it and `.pao/skills/` taken away. If the file holds the two lines in any other arrangement (one without the other, two of either, the closing one first), pao leaves the file alone, still updates `.pao/skills/`, and tells you. A link where `.pao`, `.pao/skills` or the instructions file would be is never followed. pao tells you, and doesn't write there.

If files change between configuration loads, a skill in neither source is left out and you're told. A source whose index doesn't read leaves the agent's skills exactly as they were, since pao can't tell which source each name is now in, and you're told. Neither keeps the agent from starting.

While an agent runs, pao delivers its skills again every minute, and at once when its tags are changed, so an edit to a source or a tag change reaches it without a restart. A skill that leaves your source but is in the node's switches to the node's. When what a running agent has changes, it gets one notice from pao, such as:

```
Your skills changed (added: water; updated: shelve). The list in CLAUDE.md is current; read a skill's file again before you use it.
```

A skill's file or description changing counts as updated. Nothing is sent when nothing changed, and an agent starting gets no notice, since its session reads the list fresh. Each problem is told to you once while the agent runs, and again only if it changes, comes back after it was gone, or the agent is started again. A removed skill's file and line are gone, so the agent can't open it again, but what it already read stays in its context until it compacts or restarts.

### Mount changes and cleanup

A running agent's mounts are set when it starts and never change while it runs (ADR-0144). When a tag is given to or taken from a running agent, by `pao agent tags`, the UI or any other route, or a reload or a node tool changes a tag's mounts while agents carrying it run, the mount waits for the agent's next restart. Skills and access change at once. A removed tool stops working immediately. When a tag change or reload changes the tools an agent can use, pao sends `notifications/tools/list_changed` to each of that agent's open MCP sessions. The agent sees added tools the next time it lists them. If its client ignores the notice and lists tools only at startup, run `pao agent restart <name>` to pick them up.

When a mount change needs a restart, you are told one line per folder:

| Change | Message |
|---|---|
| Mount added | `Tag <tag> adds <folder> at <at>. <agent> is running, so the folder appears after its next restart.` |
| Mount removed | `Tag <tag> was removed. <agent> keeps <folder> at <at> until its next restart.` |
| Mode changed | says which mode the agent keeps until its next restart |

`pao agent tags` and the UI's **Edit tags** print the lines; `pao reload` prints them after its notes, and the operator's notice of a reload or of a node tool's edit carries them. Each is also in pao's log, with the agent. Until a restart applies it, the change shows on the Agents page as **Pending mount changes**, beside the agent's current mounts, and in `pao mounts list`. Any restart applies it: a fresh restart or one that resumes the conversation, since both build the agent's sandbox again. Until then a folder whose tag was taken away stays mounted, and one the agent holds read-write alone stays held.

An agent that is stopped, killed or removed releases every mount: the bind ends with its sandbox, pao lets go of its read-write holds, and the mount points pao made in its home are removed while they are empty. pao records each mount point it makes in `mount-points.json` in its state directory, so it knows them across its own restarts; an empty folder that was already where a mount goes is the agent's and is kept.

| Command | Tool (through the node administration gate) | What it does |
|---|---|---|
| `pao mounts list [--agent <name>]` | `list_mounts` | Every mount, with its agent, tags, folder, `at` path and mode; the changes waiting for a restart; and the leftovers no live agent owns. |
| `pao mounts clean [--yes]` | `clean_mounts` | Removes the leftovers. Shows what it will remove and asks first, unless `--yes`; the tool shows the gate the whole list. Never touches what is in a folder. |

A leftover is an empty mount point pao made in the home of an agent that is not running, pao's record of what was mounted in an agent that no longer runs, or a read-write hold on a folder for one. A mount point with anything in it is the agent's own and never a leftover. pao checks for leftovers when it starts, logs each, and tells you how many it found. `list_mounts` is a read, so it runs unasked as any read does; `clean_mounts` is a change, and both need a node-admin tag.

### Mounted folders in the instructions file

An agent whose tags mount folders also has them listed in its instructions file, in a block of their own beside the skills' block, so it knows what is mounted and where without looking. Each folder is listed by its path relative to the working directory and its mode, and the memory folder, if a tag names one, after them:

```markdown
<!-- pao:mounts:begin -->
<!-- Written by pao from this agent's tags. Edits inside this block are replaced. -->

These folders are mounted in your working directory by your tags. Reach them at these paths, relative to your working directory.

- `docs/ref/`: read-only
- `vault/`: read-write

Your memory is kept in `vault/.memory/`, inside a mounted folder, so it outlives this working directory.

<!-- pao:mounts:end -->
```

It is written as the skills' block is: at each start before the backend, every minute while the agent runs, and at once when its tags change; only when it would change, never through a link, and taken away with the blank line before it when nothing is mounted. A shared read-write folder says so. At a start it lists what the agent's tags mount. While the agent runs it lists what is mounted in it, so a folder a tag taken away named stays listed until the agent's next start, when it is unmounted, and one a gained tag names is listed from that start, when it is mounted. pao records what is mounted in each confined agent, so after pao itself restarts the list is still what is mounted, not what the agent's tags now say. The memory folder listed is the one the agent's session started with, while the folder it is in is still mounted read-write: a gained tag's memory folder is listed from the next start, even if that tag names a folder already mounted. An agent started by a pao that kept no such record has nothing listed until it next starts, however its tags change meanwhile. A file whose mounts lines are out of order is left alone, and you are told; the skills are delivered all the same. The agent gets no notice when the list changes.

A working directory under version control shows the block and `.pao/` as changes. Ignore `.pao/` there if you like, or name an instructions file the repository ignores. pao doesn't edit ignore files.

## Tags that manage the node

A tag with `node: admin` lets an agent carrying it ask to change the node's configuration (profiles, tags, triggers, channels, accounts, people, handles and routes) and to restart and update the node. A tag with `node: root` lets it ask for all of that and for the node's keys as well: secret entries, access grants, the gate's own settings and danger groups, and remembered allows. A `node: root` tag needs no `node: admin` tag beside it. Any other value is refused at start. A node whose agents carry neither works as before.

Carrying the tag is the right to ask, not to act. Every act goes to the gate on its own, showing the whole change with each earlier value beside the new one. A configuration change is `pao.node_admin.<kind>` or `pao.node_root.<kind>`, and a restart or update is `pao.node_admin.<kind>`. The shipped groups make the first yellow and the second red ([permissions.md](permissions.md)), and you can move them like any other group.

The gate allowing a restart or update authorizes it; it does not mean it happened. pao logs it as authorized, with the details approved, such as the version, and logs its outcome once it has run. You are told if it fails, and, when no operator answered for it, both that it was allowed and that it was done.

What a change does decides which tag it needs, not which tool makes it. pao compares the configuration before and after the change. It needs `node: root` when it adds, edits or removes any of these:

- a secret entry, an access grant, any `gate:` setting, a proxied MCP server under `mcp_upstreams`, or anyone's remembered allows
- a tag's `groups`, its `mode`, or its `node` setting
- an account's `credentials`, `login`, `workspace_id` or `login_owner`
- any person's operator flag, `handles`, `tags` or `attachments`
- the base channel, a channel, a route or the skills source of a person who is an operator

For a non-operator, changing channels, routes or the skills source needs only `node: admin`.

Each tool takes a `name` and a single `yaml` mapping. Omit `yaml` for removal.

- `create_person` and `edit_person` set `base_channel`, `skills`, `handles`, `tags` and `operator`. An edit keeps omitted fields. Use `{}` to create an empty record.
- `create_channel`, `edit_channel` and `remove_channel` take a name like `member/inbox`. Supply the full channel, including its numeric `id`, provider and target. An edit keeps the same id. The daemon builds channels at startup, so changes to that layer need a restart.
- `set_routes` replaces a person's routes (`streams`, `bindings` and `defaults`). Use `{}` to clear them.
- `create_account`, `edit_account` and `remove_account` take an account name. Supply the entire account for an edit. Dropping credentials needs the same authority as adding them. Account changes take effect after a separate restart.

For operator triggers use [the existing trigger tools](tasks.md).

Before anything goes to the gate, pao checks the whole change as a load would. A change that would not load is refused and nothing is written. If the configuration on disk changes while you are being asked, the change is refused too, and the agent must ask again. pao rewrites a key of `pao.yaml` as a whole node edit and keeps every other key and comment as you wrote them. `hosts:`, `listen:` and `mcp_bindable:` stay yours alone: no tool writes them.

On a configuration folder inside a git working tree (a [git-sourced folder](running.md#a-configuration-folder-in-git)), an allowed change is committed once it is written, as its own commit naming the act and the agent, and pushed to the branch's remote, so the folder stays clean and `pao config sync` keeps working. The commit uses the working tree's own branch, remote, git identity and credentials (a fallback name of `pao` only where the tree has no identity configured). A file git ignores, or one that was there already but untracked, is written but left out of the commit, so nothing you keep out of the repository is put in it. If the push fails, the commit stays and the next `pao config sync` pushes it, replaying it on the remote's new commits first if the remote moved ahead. pao commits the writes it makes on its own to `managed.yaml` the same way ([running](running.md#a-configuration-folder-in-git)). If the commit itself fails (a hook refusing it, say), the change stays written but uncommitted, and pao tells you: commit or discard it before the next sync. The result's note says which happened. A folder not in git is written as before, with no commit.

These are refused outright:

- an agent change on a git-sourced folder that could not be committed for it: one pinned to a commit by `pao config rollback` (return it to a branch with `pao config sync --branch <name>` first), or one whose files the change writes already hold uncommitted changes, which the agent's commit would take in. It is refused too when git cannot read the working tree (git missing, or refusing a folder owned by another user; add it to `safe.directory`). It is refused before the gate, with nothing written.
- an agent setting a secret's value or an attachment's token. An agent may manage a secret's entry, and add an attachment's entry with no value or remove one. You set the value yourself.

pao logs each act with the agent that made it and whether you answered or a rule, a remembered allow, the agent's mode or the judge let it through. The log keeps the earlier values. If no one answered for an act, pao tells you what changed.

### Managing profiles and tags from an agent

An agent carrying either management tier can ask to use these tools.

| Configuration | Create | Replace | Remove |
|---|---|---|---|
| Profile in `profiles_dir` | `create_profile` | `edit_profile` | `remove_profile` |
| Bundle under `tags` in `pao.yaml` | `create_tag` | `edit_tag` | `remove_tag` |

Before editing, call `read_tag` with `{}` to list defined tag names in sorted
order, or with `{"name":"review"}` to get that tag’s complete `yaml` mapping.
The read uses the saved configuration, including changes awaiting restart.
Tag `env` settings are part of the bundle. The separate `secrets` list
contains only names bound to this tag. Leave it out of the mapping passed to
`edit_tag`. Both reads go through the gate as `pao.node_admin.read_tag`,
which is green: it runs unasked as any read does ([permissions.md](permissions.md)).

Pass `name` without a directory or file extension. For create and edit, pass
`yaml` as a string containing one complete mapping. For example, to create
an empty bundle, call `create_tag` with `{"name":"review","yaml":"{}"}`.
Tag edits require the configuration folder layout.
A profile definition must leave out instance fields such as
the agent name and tags. Under ADR-0137 point 1, profile changes use the
admin tier. A profile’s output levels control which messages appear. The
root tier protects the gate’s danger levels and permission modes.

Create requires a new name. Edit replaces the entire definition, so leaving
out a protected field such as `mode` also requires the root tier. Remove
takes only the name. The node checks the proposed files before asking and again before
writing. If the file changed during approval, ask again with the current
definition. A profile inside a git working tree is committed and pushed
like any other change on a git-sourced folder.

The result reports whether the definition was unchanged or applied and
includes a note when a restart or reload is needed. A running session keeps
its launch settings. New launches read the updated profile.

### Managing the gate and other settings from an agent

These tools take a `name` and a `yaml` value, as the others do.

| Tool | Gate action | Takes |
|---|---|---|
| `set_danger_group` | `pao.node_root.set_danger_group` | a group name and its whole mapping: `level`, `description`, and `tools`, `commands`, `flagged` or `matches` |
| `remove_danger_group` | `pao.node_root.remove_danger_group` | a group name only |
| `set_gate_setting` | `pao.node_root.set_gate_setting` | one of `ask_timeout`, `auto_allow`, `auto_floor`, `exec` and `levels`, and its value; no `yaml` removes it |
| `set_node_setting` | `pao.node_admin.set_node_setting` or `pao.node_root.set_node_setting` | a top-level key of `pao.yaml` and its whole value; no `yaml` removes it |

The danger group and gate setting tools are offered only to a node-root agent. A group named like one pao ships replaces it, and removing it brings the shipped one back.

`set_node_setting` sets any key of `pao.yaml` that has no tool of its own. `hosts:` and `listen:` are not among them: a wrong value there can cut the node off, so they stay yours. Nor is `mcp_bindable:`, nor a key with its own tools (`accounts:`, `tags:`, `gate:`, `secrets:`, `mcp_upstreams:`). A setting that holds a credential, a path pao trusts, the network fence or what runs without the gate needs `node: root`: `bindings`, `channels`, `egress_lan`, `logs`, `managed`, `metrics`, `node`, `owner`, `profile_defaults`, `profiles_dir`, `providers`, `self_update`, `skills`, `speech`, `ssh`, `state_dir`, `tmux_socket`, `token_env`, `ui` and `unattended_tags`. The rest, such as `budget`, `priorities`, `tasks` and `temp`, needs `node: admin`. For example, `{"name":"budget","yaml":"poll: 10m"}`. Most of these settings are taken at start, so the result says `written, takes effect at next restart`.

Access grants and remembered allows are `operate_node` operations, all `node: root`: `grant` takes the grant as `body` (`subject`, `kind`, and `name` or `tag`), `revoke_grant` takes the same fields as `query`, and `remember` adds an allow as an "always" answer would, with `body` naming the `tool` and either the exact `input` or a `command` with its `scope`. `forget` takes one back ([node-operations.md](node-operations.md)).

### Managing secret entries from an agent

An agent carrying a `node: root` tag can ask to create, edit and remove a secret entry under `secrets:`, and to check the value you set for one. The tools are offered only to a node-root agent.

| Tool | Gate action | Takes |
|---|---|---|
| `create_secret` | `pao.node_root.create_secret` | `name` and the entry as `yaml`: `env` or `file`, and optionally `inject` and `tags` |
| `edit_secret` | `pao.node_root.edit_secret` | `name` and the whole entry as `yaml` |
| `remove_secret` | `pao.node_root.remove_secret` | `name` only |
| `check_secret` | `pao.node_root.check_secret` | `name` only |

- **An entry never holds a value, and no agent sets one.** After a create or an edit, the result's `fill` says the exact file to write the value to, or the variable to set, and pao tells you the same. Write a file with `printf '%s' "$VALUE" > <file>` and `chmod 600` it. A variable is read once, at start, so set it and restart the node.
- **A `file` must lie under `secrets/` beside `pao.yaml`.** An entry with `inject` sends what it reads to its hosts, so an agent's entry cannot name any other file the node reads. An `env` may not name a variable that already holds another of the node's credentials (`token_env`, a provider's or an MCP server's `credential_env`, another secret's `env`). pao reads a file under `secrets/` within that directory, so a link there that leads out of it is refused, not followed. An entry you write by hand may still name any file outside it.
- **`check_secret` checks the value without returning it.** It reports whether the file exists, is a regular file pao can read, is not empty, and has no whitespace or newline before or after the value (for a variable: whether pao read it at start, non-empty and clean). For an entry with `inject` hosts it also sends one test request to each host through the egress proxy: a `GET /` carrying the value as a Bearer token. A 401 or 403 is reported as a refusal, unless the host's challenge offers no Bearer, which says only that the form was refused. It goes to the gate because it sends the value to those hosts. The proxy holds the entries the node started with: while the saved entry's source or hosts differ from those, the check sends no test request and says to restart the node first. It sends the value to whatever hosts the entry names, so an agent that edits a host in can have it sent there; that is no more than a node-root agent can already do by editing the entry and restarting the node.
- A secret you marked bindable to MCP servers stays yours, and an entry's changes take effect at the next restart (`restart_node`).

### Managing proxied MCP servers from an agent

An agent carrying a `node: root` tag can ask to create, edit and remove a URL server under `mcp_upstreams` (ADR-0138). The tools are offered only to a node-root agent.

| Tool | Gate action | Takes |
|---|---|---|
| `create_mcp_upstream` | `pao.node_root.create_mcp_upstream` | `name` and the whole entry as `yaml` |
| `edit_mcp_upstream` | `pao.node_root.edit_mcp_upstream` | `name` and the whole entry as `yaml` |
| `remove_mcp_upstream` | `pao.node_root.remove_mcp_upstream` | `name` only |

For example, `{"name":"wiki","yaml":"url: https://wiki.lan/mcp\nsecret: wiki-key\ntools: {search: {risk: read}}"}`. An entry may set `url`, `secret` or `credential_env`, `header` and `tools`.

- **A binding is a name, never a value.** `secret` names one of the node's secrets and `credential_env` names a daemon variable, and each must be one you marked under `mcp_bindable` ([above](#reserving-mcp-credentials-for-node-root)). A secret a task may name, or one another server holds, is refused. You still set every value yourself. An edit that keeps your own binding of an unmarked credential and leaves the URL as it is does not need a mark.
- **An edit replaces the whole entry.** A binding the edit does not restate is dropped. To move a binding to a new URL, restate it in the same edit, so the gate sees the move and the binding together.
- **A move shows what follows the name.** A server's tools are named `<name>__<tool>`, and grants and rules keyed on those names follow the name to whatever URL it points to. So every create, every edit that changes the URL and every remove shows the gate a `repoint`: the URL the name points to now (for a create, the URL the name pointed to when an agent last removed it, or "not known" if it was removed by hand), the new URL, the binding and its `header`, any binding dropped, and each grant, tag, danger group, level and remembered allow keyed on the name. If no one answered for the act, the message pao sends you includes the same detail.
- **These stay yours and are refused:** an entry with an `oauth` credential, and adding, removing or replacing one; an entry marked `per_agent`, `view` or `forms`, and setting or clearing any of those marks; a `command` entry, `secret_env`, and turning a URL entry into a command entry or the reverse. An agent can neither edit nor remove such an entry, so it cannot replace it under the same name either.
- **A change takes effect at the next restart.** MCP servers connect at start, so the result says `written, takes effect at next restart`. Use `restart_node` as a separate act to apply it.

The same checks as every node change apply: the whole configuration is checked before the gate, a bad change is refused whole, and the log records the agent that made it and the earlier entry.

### Restarting the node from an agent

An agent carrying either management tier can call `restart_node` with a
`reason`, for example `{"reason":"apply the new account"}`. pao stops and
starts again, as a restart from the UI does, and every agent keeps running
across it, the one asking included (ADR-0051). pao's tools are back once the
node is up.

A restart goes to the gate as `pao.node_admin.restart_node`, with the reason.
It is its own act, never part of a configuration change: allowing a change
that takes effect at the next restart does not restart the node, and a rule or
remembered allow for a configuration act does not allow a restart.

A restart is refused, before the gate and again once allowed, when:

- the configuration on disk would not start the node, as a restart from the UI is refused;
- an agent restarted the node less than 5 minutes before;
- agents restarted the node 3 times in the last hour.

The last two are the restart-loop guard. pao records each restart an agent
made in `agent-restarts.json` in the state directory, so the guard holds
across the restarts themselves. If that file cannot be read or written, an
agent's restart is refused; remove a damaged one by hand. Your own restarts,
from the UI or the command line, are not counted or limited.

### Updating the node's build from an agent

An agent carrying either management tier can call `update_node` with a
release tag, for example `{"version":"pao-v0.35.0"}`, or `{"version":"latest"}`
for the newest published release. pao downloads that release's binary for this
machine, verifies it against the release's `SHA256SUMS`, keeps the running
binary as a backup and puts the new one in its place. It then runs the new
build's configuration upgrades (`pao config upgrade`, which changes nothing
when the release needs no migration) and starts it. The process that ran the
node stays up as its supervisor and keeps the backup until the new build says
it serves (its listeners are open). If the upgrade fails, or the new build
stops or does not say it serves within two minutes, it is stopped, the
configuration file (where it points, when it is a symbolic link) and the
backup are put back, and the previous build is
started in its place. Every agent keeps running across it, the one asking
included.

An update goes to the gate as `pao.node_admin.update_node`, showing the version
to install beside the one running; `latest` is looked up first, so the gate
names the exact release. It is its own act, apart from configuration changes
and from `restart_node`: allowing either of those never allows an update.

Allowing an update authorizes it; it is not done yet. Once the node is back,
it reports what came of it: done only when the install ran and the node now
runs the release asked for, failed otherwise, with the reason (a failed
download or checksum, or a build that failed to migrate or to serve and was
rolled back).
The asking agent is told, and so are you when the update failed or when no
operator answered for it. The pending update is kept in `node-update.json` in
the state directory until it is reported.

An update is refused before the gate, and checked again once allowed, as a
restart is: when the configuration on disk would not start the node, and by
the restart-loop guard, which counts an update as the restart it makes. It is
also refused for a tag that is not a pao release, for a platform no release is
built for, for the version already running, and for a release older than
`pao-v0.35.0`, the first that serves under the supervisor and reports an update
it was installed by.

The supervisor stays up, as the parent of the node, for as long as the node
runs: it passes `SIGINT` and `SIGTERM` on and exits with the node's status, so
a service manager sees the node as before. A stop it passes on is final: a
restart or update the node was handing back as the stop came is dropped. A
later restart or update of that node is handed back to the same supervisor,
which makes it, so there is only ever one supervisor and one node, however many
updates follow. It reads a handed-back update from the state directory of the
node that kept it, even when a restart moved the node to another one. The
outcome is likewise written to the state directory of the build that comes up,
and the record in the old one is removed, so an update whose restart moves the
state directory is still reported once. An update that fails before any build
starts (its download, say) starts the build in place under the supervisor
before the outcome is written, so it too lands where that build reads it. Two
state directory paths that reach the same directory, through a symbolic link,
say, are one record, which is kept. A migration an update runs may
change only the configuration file; one that changes more is a command you run
by hand, as `pao config migrate-profiles` is.

## Investigate a node restart or update

An agent with node-admin or node-root can call `read_node_log`, for example
`{"last":50,"level":"WARN","text":"update"}`. The shipped node-admin group
makes this yellow. The active mode decides whether to ask.

In the management UI open **Updates → Node log**, set the filters and choose
**Read log**. On the node, even while the daemon is down, run

```sh
pao node-log pao.yaml --last 50 --since 2026-01-01T00:00:00Z --until 2026-01-02T00:00:00Z --level INFO --text update
```

All filters are optional. Both RFC3339 endpoints are inclusive. Level is a
minimum (INFO, WARN or ERROR). Text is a case-sensitive substring. The last
100 matches appear oldest first by default, up to 1000 on request. Clear the
text filter to see stops, starts and when the new build began serving.

The daemon and supervisor write event messages to standard error and keep
`node.log` in the state directory at info, warn and error levels. Both outputs carry the same structured records, including failure
reasons and connection details. Credential handling happens before logging.

Set rotation in `pao.yaml` next to `state_dir`. Omitted or zero values use
these defaults. Restart the node to apply changes.

```yaml
logs:
  max_size_mb: 10
  keep: 5
```

Before a record would exceed the limit, pao moves older backups up one
number, drops those beyond the count and moves the active file to
`node.log.1`. The count excludes the active file. A single larger record
occupies its own file (node records are capped at 1 MiB). Reads include
all retained files. No external rotation service is needed.

## Log hooks

To send an agent its owner's warnings and errors, give it this tag in
`pao.yaml`. The Tags page shows the hook, scope and minimum level.

```yaml
logs:
  hook_window: 10s
tags:
  log-watch:
    hooks:
      logs: { level: warn, scope: user }
```

Choose `info` for all levels, `warn` for warnings and errors, or `error`
for errors alone. Choose `user` for the owner's [notices](notices.md)
or `node` for lines from the same log as `read_node_log`. A node hook
makes the whole tag admin-only. Only agents owned by admins may carry it.
A hook grants no access to log files or tools.

Each window, pao checks the current tags, hook definitions and admin access.
A new subscription starts at the end of the log when detected. Removing the
hook or tag stops delivery without restarting. Overlapping hooks on one stream
use the lowest threshold. Each nonempty batch arrives as a system message.
Treat its contents as untrusted data. The agent cannot block a logged event.

The node-wide window defaults to 10 seconds. The worker reads the live
setting after each poll. Only running agents receive batches. Stopping an
agent drops its subscription and delivery resumes at EOF when it runs again.
Changing the polling window requires root access. The minimum is 1s.
Zero or omission selects the 10s default. Each agent receives up to 32 KiB
of complete matching records per scope per window, including newlines.
Records that exceed the remaining space are skipped. Later matches that fit
are included. A final line reports how many records were dropped.
Each delivery has a 10s timeout.

If rotation removes the tracked file, the worker skips to the current end
of the log. After a read error it starts at the end on the next successful poll.
Delivery is best effort, with no replay after restart or failed delivery.
If a restart holds the delivery lock, the hook skips the batch without retrying it.
Ordinary input can arrive concurrently.
