// The node's management API, called from the page pao serves. The session
// cookie pao sets at login carries the identity; every call also sends the
// header that marks it as the UI's own, which a page on another site cannot
// add, so a mutating call cannot be forged from elsewhere.

export class Unauthorized extends Error {
  constructor() {
    super("not signed in");
  }
}

export class APIError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

// mustBeOK throws for an answer that is not a success, with the node's reason
// when it gave one.
async function mustBeOK(res: Response): Promise<void> {
  if (res.status === 401) throw new Unauthorized();
  if (res.ok) return;
  let msg = res.statusText;
  try {
    const j = await res.json();
    if (j && typeof j.error === "string") msg = j.error;
  } catch {
    // not JSON: keep the status text
  }
  throw new APIError(res.status, msg);
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { "X-Pao-UI": "1" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  await mustBeOK(res);
  // An answer with no body, such as 204 or 202, has nothing to read.
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

// HeldMount is a folder mounted in a running agent.
export interface HeldMount {
  agent: string;
  tags: string[];
  folder: string;
  at: string;
  path: string;
  mode: "rw" | "ro";
}

export interface Agent {
  current_task?: { id: string; title: string; status: string };
  profile?: string;
  name: string;
  // The backend's sign-in guidance for this agent on the local node.
  workdir?: string;
  login_issue?: string;
  tags: string[];
  // mounts are the folders mounted in a running agent; pending_mounts a line
  // for each change to them that waits for its next restart (ADR-0143)
  mounts?: HeldMount[];
  pending_mounts?: string[];
  backend: string;
  state: string;
  starting?: boolean;
  session_pending?: boolean;
  hook_review?: boolean;
  start_error?: string;
  flag: "active" | "idle" | "unused" | "stopped";
  last_activity?: string;
  temporary: boolean;
  // user is the person the agent belongs to
  user?: string;
  // launched_by is who launched a temporary agent ("operator" or
  // "agent:<name>"); it reaches the agent while the agent exists
  launched_by?: string;
  // answers names the channel a temporary agent answers in because it was
  // launched onto it (ADR-0079)
  answers?: string;
  // one_off says a task launched the agent: it has end only, and its home
  // is collected when it ends (ADR-0121 point 3)
  one_off?: boolean;
  // mode is the agent's permission mode in effect: ask, auto, skip or plan (ADR-0094)
  mode?: string;
  // mode_set is the agent's own mode; absent for none, which is ask
  mode_set?: string;
  // mode_from are the tags the mode in effect is taken from where it is not
  // the agent's own
  mode_from?: string[];
  // mode_unconfined is set where the mode in effect is auto but the agent's
  // session was not started confined, so it is asked as in ask mode
  mode_unconfined?: boolean;
  // stale is set on an agent taken back after a restart of pao that has not
  // reached pao on a new link since (ADR-0051 point 4)
  stale?: boolean;
  can_resume?: boolean;
  // builtin_tools is what it has of its backend's own tools; absent for a
  // backend pao has no list of (ADR-0119 point 5)
  builtin_tools?: BuiltinTools;
}

// BuiltinTools is what an agent has of its backend's built-in tools, and which
// setting turned the rest off (ADR-0119 point 5). It is read-only here.
export interface BuiltinTools {
  on: string[];
  off: string[];
  // limited are deny rules for tools it has, such as Bash(rm *)
  limited: string[];
  // kept are tools the setting would have turned off, left on because pao's
  // own tools are reached through them
  kept: string[];
  // form is "disable", "all" or "keep"; "" when nothing is turned off
  form: "" | "disable" | "all" | "keep";
  // from is "own" for the template's or launchProfile's setting, "default" for the
  // node's profile_defaults
  from: "" | "own" | "default";
  version: string;
}

// AgentMode is an agent's own mode, the mode in effect, and the tags the mode
// in effect is taken from where they differ (ADR-0094 point 6).
export interface AgentMode {
  set: string;
  mode: string;
  from?: string[];
  unconfined?: boolean;
}

export interface NodeInfo {
  node: string;
  build: string;
  agents: Agent[];
}

// The shapes below are the node's own JSON (internal/channel/local): a field
// named here must be one the node sends.

export interface BudgetWindow {
  // left is the share of the window left, in percent.
  left: number;
  resets?: string;
}

export interface Budget {
  account: string;
  // state is "unmetered", "readable", "unknown" or "fault".
  state: string;
  week?: BudgetWindow;
  five_hour?: BudgetWindow;
  fault?: string;
  // unknown says why the figure the account's agents report is unknown, when
  // state is "unknown"; week and five_hour are then the last figure reported.
  unknown?: string;
  retrying?: string;
  headroom: boolean;
}

export interface Profile {
  file: string;
  // name is the agent the profile defines; empty for an invalid file.
  name: string;
  // template is the template the agent runs on (ADR-0065).
  template?: string;
  backend?: string;
  tags: string[];
  // status is "loaded", "restart_to_apply", "not_applied" or "invalid".
  status: string;
  running: boolean;
  error?: string;
}

export interface ProfileFile extends Profile {
  text: string;
}

export interface ProfileDraft {
  name: string;
  workdir: string;
  // profile is the template the new agent runs on; empty for the node's only
  // template a new agent can be made on.
  profile: string;
  tags: string[];
}

// Template is a template in the profiles directory, named by its file. The UI
// reads templates; it does not write them.
export interface Template {
  name: string;
  backend?: string;
  // account is the account its agents draw on unless their own names another.
  account?: string;
  // error is why the file is no template the node would load.
  error?: string;
  // drafts is set when the node can make a new agent's file on it.
  drafts?: boolean;
}

export interface TemplateFile extends Template {
  text: string;
}

export const login = (token: string) => call<void>("POST", "/ui/api/login", { token });
export const logout = () => call<void>("POST", "/ui/api/logout");
export const session = () => call<void>("GET", "/ui/api/session");
export const node = () => call<NodeInfo>("GET", "/v1/node");

// Caveat is one thing pao does not enforce: a short title, what it means in a
// sentence, and what the operator can do about it.
export interface Caveat {
  key: string;
  title: string;
  means: string;
  remedy: string;
}

// Caveats is what pao does not enforce on this node: for every agent, and for
// each agent that has a caveat now. An agent with none is not listed.
export interface Caveats {
  node: Caveat[];
  agents: { agent: string; caveats: Caveat[] }[];
}

export const caveats = () => call<Caveats>("GET", "/v1/caveats");

export const budget = () => call<Budget[]>("GET", "/v1/budget");
export const profiles = () => call<Profile[]>("GET", "/v1/profiles");
export const profile = (file: string) => call<ProfileFile>("GET", `/v1/profiles/${encodeURIComponent(file)}`);
export const createProfile = (text: string) => call<Profile>("POST", "/v1/profiles", { text });
export const saveProfile = (file: string, text: string) => call<Profile>("PUT", `/v1/profiles/${encodeURIComponent(file)}`, { text });
export const draftProfile = (d: ProfileDraft) => call<{ text: string }>("POST", "/v1/profiles/draft", d);
export const templates = () => call<Template[]>("GET", "/v1/templates");
export const bundles = () => call<Bundle[]>("GET", "/v1/bundles");
export const fences = () => call<{ rules: Fence[] }>("GET", "/v1/policy/rules").then((r) => r.rules);
export const skillsView = () => call<Skills>("GET", "/v1/skills");
export const backends = () => call<Backend[]>("GET", "/v1/backends");
export const template = (name: string) => call<TemplateFile>("GET", `/v1/templates/${encodeURIComponent(name)}`);
export const restartNode = () => call<void>("POST", "/v1/node/restart");

// ConfigSyncState says whether the node's configuration folder is a git
// working tree it can sync (ADR-0135), and where it stands.
export interface ConfigSyncState {
  git: boolean;
  commit?: string;
  // branch is empty when a rollback pinned the folder to a commit.
  branch?: string;
}

// ConfigSync is what a sync did, as `pao config sync` reports it.
export interface ConfigSync {
  previous: string;
  current: string;
  // changed is false when the folder was already up to date.
  changed: boolean;
  branch: string;
  // pushed says the folder's own commits were pushed to the remote first.
  pushed: boolean;
  applied: string[];
  notes: string[];
  // restart_only are changed settings only a restart puts in effect; when
  // there are any the node did not reload.
  restart_only: string[];
  // reload_error says why the folder moved but the node did not reload.
  reload_error?: string;
}

// configSyncState is null on a node that serves no sync, as one started
// without a configuration file does.
export const configSyncState = () =>
  call<ConfigSyncState>("GET", "/v1/config/sync").catch((err) => {
    if (err instanceof APIError && err.status === 404) return null;
    throw err;
  });
export const syncConfig = () => call<ConfigSync>("POST", "/v1/config/sync");

export interface Question {
  id: string;
  agent: string;
  tool: string;
  text: string;
  asked: string;
  // the programs an "always" may remember more widely than exactly, when it may
  binaries?: string[];
}

// Scope is how much of a command an "always" remembers: exactly it (""), or
// it with any arguments ("any").
export type Scope = "" | "any";

export interface LaunchProfile {
  name: string;
  description: string;
  backend: string;
  model?: string;
  account?: string;
  instructions?: string;
  share_login?: boolean;
  // builtin_tools is what an agent spawned from it would have of its
  // backend's own tools
  builtin_tools?: BuiltinTools;
}

// LaunchProfileDetail is one launchProfile: what a spawn from it runs on, carries and starts in.
export interface LaunchProfileDetail {
  name: string;
  description: string;
  file: string;
  backend: string;
  account?: string;
  command: string;
  format: string;
  transcript?: string;
  tools: string[];
  model?: string;
  instructions?: string;
  share_login?: boolean;
  workdir: { git?: { url: string; ref?: string; dir?: string }; files: string[] };
  agents: string[];
}

// A tag the node knows: held, the operator may give it to a task or trigger;
// carried, an agent here would run a task tagged with it.
export interface Tag {
  name: string;
  held: boolean;
  registered: boolean;
  carried: boolean;
}

// Bundle is a tag as a capability bundle: what it carries, and what here
// carries it (ADR-0065).
export interface Bundle {
  name: string;
  secret_names?: string[];
  env_names?: string[];
  // declared says the tag has a bundle in the tag registry.
  declared: boolean;
  tools: string[];
  groups: TagGroup[];
  agents: string[];
  tasks: TaskRef[];
  // tool_info says where each tool comes from and how a call of it is read,
  // in the order of tools.
  tool_info: ToolInfo[];
  // skills are the skills the tag carries (ADR-0070); skills_error is why the
  // node's skills source could not be read.
  skills: SkillRef[];
  skills_error?: string;
  // unattended says a task carrying it may run under standing authorization.
  unattended: boolean;
  // granted are the access grants naming the tag, besides the operator's;
  // users are the people who carry it.
  granted: TagGrant[];
  users: string[];
  // exec is the tag's exec block, when it has one: the hosts carrying it
  // reaches with the exec tool, and the commands it admits and refuses there.
  exec?: ExecScope;
  // mounts are the folders the tag mounts into the confined agents carrying
  // it (ADR-0112), each with its mode.
  mounts: TagMount[];
  // secrets are the secrets the tag gives, with where an injected one goes.
  secrets: SecretGrant[];
  // ssh are the destinations eligible for signing with the node key.
  ssh: string[];
  // launch_tools are the backend's built-in tools the tag adds at launch.
  launch_tools: string[];
  // mode is the permission mode the tag carries; sandbox the backend's
  // sandbox mode it sets; loopback lets a confined shell bind local
  // listeners; task_admin makes it a task-admin tag; node is the
  // node management level it gives ("admin" or "root").
  mode?: string;
  sandbox?: string;
  loopback?: boolean;
  task_admin?: boolean;
  node?: string;
}

export interface SecretGrant {
  name: string;
  inject_hosts?: string[];
  inject_env?: string;
}

export interface TagMount {
  folder: string;
  mode: "ro" | "rw";
  // concurrent says more than one agent may hold it read-write at once.
  concurrent?: boolean;
  // at is where in each agent's home it is mounted, relative to the home
  // (ADR-0121 point 5).
  at: string;
  // memory is the memory folder's path, relative to the home of each agent
  // carrying the tag (ADR-0116); absent where it holds none.
  memory?: string;
}

export interface ExecScope {
  hosts: string[];
  allow: ExecAllow[];
  deny: ExecDeny[];
}

export interface ExecAllow {
  binary: string;
  sudo?: string;
  subcommands?: string[];
  flags?: string[];
  options?: Record<string, string[]>;
  any_flags?: boolean;
  args?: string[];
  env?: string[];
  via?: string[];
  redirects?: string[];
}

export interface ExecDeny {
  binary: string;
  subcommands?: string[];
  flags?: string[];
  args?: string[];
  sudo?: string;
}

// Fence is a deny or an ask rule: on the tool as the gate names it ("pao."
// and the pao-side name for a proxied tool or exec, a built-in's own name),
// over the call's input. source is "policy" for the node's rules file, or
// "tag" with tag naming it.
export interface Fence {
  tool: string;
  match?: string;
  input?: string;
  effect: "deny" | "ask";
}

export interface ToolInfo {
  name: string;
  server?: string;
  command?: boolean;
  // risk is how the gate reads a call; none means unclassified, so asked.
  risk?: string;
}

export interface SkillRef {
  name: string;
  description?: string;
  missing?: boolean;
}

export interface TagGrant {
  subject: string;
  kind: string;
}

// TagGroup is one of a tag's danger groups (ADR-0114): what it names is at
// its level for every caller, and description says what allowing it does.
export interface TagGroup {
  name: string;
  level: "green" | "yellow" | "red";
  description?: string;
  tools: string[];
  matches: ToolMatch[];
  // commands are programs, a flagged one spelled with its options.
  commands: string[];
}

// ToolMatch names a tool's calls whose input match matches.
export interface ToolMatch {
  tool: string;
  match: string;
}

export interface TaskRef {
  id: string;
  title: string;
}

export interface Spawned {
  name: string;
}

export interface KillResult {
  harvest: { id: string; complete: boolean };
  workdir_kept: boolean;
  // not_collected is an end without a harvest, as asked (ADR-0092).
  not_collected?: boolean;
  // workdir_retained is a directory left in place on purpose, not a failed removal.
  workdir_retained?: boolean;
}

export const questions = () => call<Question[]>("GET", "/v1/questions");
export const decide = (id: string, decision: "allow" | "always" | "deny", reason = "", scope: Scope = "") =>
  call<void>("POST", "/v1/decisions", { id, decision, reason, scope });
export const launchProfiles = () => call<LaunchProfile[]>("GET", "/v1/launch-profiles");
// LaunchProfileFailure is a profile file the node left out, and why: the other profiles
// still load.
export interface LaunchProfileFailure {
  file: string;
  error: string;
}
export const launchProfileFailures = () => call<LaunchProfileFailure[]>("GET", "/v1/launch-profile-failures");
// Notice is a condition the operator must know of, shown as a banner until
// dismissed: what failed and why, and since when it has read so.
export interface Notice {
  key: string;
  text: string;
  since: string;
  rev: number;
}
export const notices = () => call<Notice[]>("GET", "/v1/notices");
// dismissNotice hides a notice, as it read at rev, until its condition
// changes or clears and comes back.
export const dismissNotice = (key: string, rev: number) => call<void>("POST", "/v1/notices/dismiss", { key, rev });
export const launchProfile = (name: string) => call<LaunchProfileDetail>("GET", `/v1/launch-profiles/${encodeURIComponent(name)}`);
export const tags = () => call<Tag[]>("GET", "/v1/tags");
export const agentAction = (name: string, action: "start" | "stop" | "restart" | "resume") =>
  call<void>("POST", `/v1/agents/${encodeURIComponent(name)}/${action}${action === "start" ? "?wait=false" : ""}`);
// An empty channel leaves it to pao, which picks the node's only channel.
// spawn starts a temporary agent; an empty user is the node's owner, whom the
// operator acts for (ADR-0078). A seed, a harvest's id, makes its working
// directory from that harvest; empty starts it fresh (ADR-0089). A mode is
// the agent's own permission mode; empty sets none (ADR-0094).
export const spawn = (launchProfile: string, name: string, channel = "", user = "", takeOver = false, seed = "", mode = "", tags: string[] = []) =>
  call<Spawned>("POST", "/v1/temp", {
    profile: launchProfile,
    tags,
    name,
    channel,
    ...(user ? { user } : {}),
    ...(takeOver ? { take_over: true } : {}),
    ...(seed ? { seed } : {}),
    ...(mode ? { mode } : {}),
  });
// kill ends a temporary agent, harvesting it first; with collect false it is
// ended with nothing kept (ADR-0092).
export const kill = (name: string, collect = true) =>
  call<KillResult>("DELETE", `/v1/temp/${encodeURIComponent(name)}${collect ? "" : "?collect=false"}`);

// collect harvests a stopped agent the operator launched without ending it:
// its home is copied and it stays as it is (ADR-0121 point 3).
export const collect = (name: string) => call<Harvest>("POST", `/v1/temp/${encodeURIComponent(name)}/collect`);

// A temporary agent a restart left behind (ADR-0084): pao has no record of it,
// but its working directory is there, and its session may still run.
export interface Left {
  name: string;
  running: boolean;
  // Why a running session was not taken back: pao has no record of it, or the
  // agent's profile changed since it began.
  reason?: "no-record" | "not-verified";
  // Whether ending it can first harvest its work.
  collectable: boolean;
}
export const leftAgents = () => call<Left[]>("GET", "/v1/temp/left");

export type TaskStatus = "draft" | "open" | "paused" | "assigned" | "running" | "blocked" | "done" | "failed" | "canceled";

export interface TaskAttachments {
  tools?: string[];
  scripts?: string[];
  // the name of a secret, never its value
  secret?: string;
  // a ref of the profile's repository the run checks out
  checkout?: string;
}

export interface TaskLogEntry {
  at: string;
  by: string;
  kind: string;
  status?: TaskStatus;
  text?: string;
}

export interface Task {
  id: string;
  // a task the operator dismissed from needs attention
  dismissed?: boolean;
  title: string;
  description: string;
  done: string;
  how?: string;
  profile?: string;
  tags: string[];
  owner: string;
  // the agent that made the operator's task, where one did
  maker?: string;
  parent?: string;
  // the trigger whose firing made it
  trigger?: string;
  attachments?: TaskAttachments;
  // every call of its run goes to the gate, even where it would run unattended
  still_ask?: boolean;
  priority?: string;
  status: TaskStatus;
  assignee?: string;
  one_off?: boolean;
  removed?: boolean;
  // its assignee has gone quiet
  stalled?: boolean;
  // it holds text the operator has not accepted: its runs go to the gate
  unaccepted?: boolean;
  // it went live unaccepted and is handed out to no one until the operator
  // accepts it; rejecting it cancels it
  awaits_acceptance?: boolean;
  created: string;
  updated: string;
  log?: TaskLogEntry[];
  dropped?: number;
  folder: string;
}

export interface NewTask {
  title: string;
  description: string;
  done: string;
  how?: string;
  profile?: string;
  tags: string[];
  parent?: string;
  attachments?: TaskAttachments;
  still_ask?: boolean;
  // record it without handing it out until it is promoted (ADR-0115)
  draft?: boolean;
}

export const tasks = () => call<Task[]>("GET", "/v1/tasks");
export const getTask = (id: string) => call<Task>("GET", `/v1/tasks/${encodeURIComponent(id)}`);
export const createTask = (t: NewTask) => call<Task>("POST", "/v1/tasks", t);
export const resumeTask = (id: string) => call<Task>("POST", `/v1/tasks/${encodeURIComponent(id)}/resume`);
export const dismissTask = (id: string) => call<Task>("POST", `/v1/tasks/${encodeURIComponent(id)}/dismiss`);
export const retryTask = (id: string) => call<Task>("POST", `/v1/tasks/${encodeURIComponent(id)}/retry`);
export const acceptTask = (id: string) => call<Task>("POST", `/v1/tasks/${encodeURIComponent(id)}/accept`);
export const rejectTask = (id: string, reason: string) =>
  call<Task>("POST", `/v1/tasks/${encodeURIComponent(id)}/reject`, { reason });
export const promoteTask = (id: string) => call<Task>("POST", `/v1/tasks/${encodeURIComponent(id)}/promote`);
export const cancelTask = (id: string, reason: string) =>
  call<Task>("POST", `/v1/tasks/${encodeURIComponent(id)}/cancel`, { reason });

// A trigger fires a task, or reminds its owner, on a schedule, by hand, or by a call (ADR-0060).
export type SignalKind = "time" | "manual" | "call";

export interface Signal {
  kind: SignalKind;
  every?: string;
  daily?: string;
  // "Mon 07:30": a day and a time of day, in the node's time zone
  weekly?: string;
}

export interface TriggerTask {
  allow_duplicates?: boolean;
  title: string;
  description: string;
  done: string;
  how?: string;
  profile?: string;
  tags: string[];
  attachments?: TaskAttachments;
  still_ask?: boolean;
  // each fired task's priority; empty is the node's default
  priority?: string;
}

export interface TriggerEntry {
  at: string;
  text: string;
  task?: string;
}

export interface Trigger {
  name: string;
  owner?: string;
  signal: Signal;
  task?: TriggerTask;
  notify?: string;
  state?: "active" | "paused";
  created?: string;
  fired?: string;
  last_task?: string;
  log?: TriggerEntry[];
  // the agent that set the operator's trigger, where one did
  maker?: string;
  // an agent set it without the operator's answer: the tasks it fires go to the gate
  unaccepted?: boolean;
}

export interface SetTrigger {
  trigger: Trigger;
  // a new call trigger's key, shown this once
  key?: string;
}

export const triggers = () => call<Trigger[]>("GET", "/v1/triggers");
export const getTrigger = (name: string) => call<Trigger>("GET", `/v1/triggers/${encodeURIComponent(name)}`);
export const setTrigger = (t: Trigger) => call<SetTrigger>("PUT", `/v1/triggers/${encodeURIComponent(t.name)}`, t);
export const removeTrigger = (name: string) => call<void>("DELETE", `/v1/triggers/${encodeURIComponent(name)}`);
export const fireTrigger = (name: string, payload: string) =>
  call<Task & { duplicate?: boolean }>("POST", `/v1/triggers/${encodeURIComponent(name)}/fire`, { payload });
export const resumeTrigger = (name: string) => call<Trigger>("POST", `/v1/triggers/${encodeURIComponent(name)}/resume`);
export const acceptTrigger = (name: string) => call<Trigger>("POST", `/v1/triggers/${encodeURIComponent(name)}/accept`);
export const unscheduleTrigger = (name: string) => call<Trigger>("POST", `/v1/triggers/${encodeURIComponent(name)}/unschedule`);
export const rotateTriggerKey = (name: string) => call<{ key: string }>("POST", `/v1/triggers/${encodeURIComponent(name)}/key`);

export interface Channel {
  name: string;
  kind: string;
  groups: string[];
}

export interface Binding {
  agent: string;
  stream?: string;
  to: string;
  level?: string;
  prefix?: string;
  // "config" or "runtime"; a config binding is changed in the configuration
  from?: string;
  // the channels a stdout binding's output reaches now, by name; set in a listing
  channels?: string[];
}

export interface BindingList {
  bindings: Binding[];
}

export interface ChannelDefault {
  mirror?: boolean;
  channel?: string;
  agent: string;
}

export interface ChannelDefaults {
  version: number;
  defaults: ChannelDefault[];
}

export interface DefaultChange {
  channel: string;
  agent?: string;
  previous?: string;
  left?: string;
}

export const channels = () => call<Channel[]>("GET", "/v1/channels");
export const bindings = () => call<BindingList>("GET", "/v1/bindings");
export const bind = (b: Binding) => call<Binding>("POST", "/v1/bindings", b);
export const unbind = (b: Binding) => {
  const q = new URLSearchParams({ agent: b.agent, to: b.to });
  if (b.stream) q.set("stream", b.stream);
  return call<Binding>("DELETE", `/v1/bindings?${q}`);
};
export const channelDefaults = () => call<ChannelDefaults>("GET", "/v1/channels/defaults");
export const setDefault = (channel: string, agent: string, mirror = false) =>
  call<DefaultChange>("PUT", `/v1/channels/${encodeURIComponent(channel)}/default`, { agent, mirror });
export const clearDefault = (channel: string) =>
  call<DefaultChange>("DELETE", `/v1/channels/${encodeURIComponent(channel)}/default`);

export interface HarvestFile {
  path: string;
  size: number;
  // when the operator added it; absent for a file the run left
  added?: string;
}

// HarvestChange is one change the operator made to a harvest after its run.
export interface HarvestChange {
  time: string;
  by: string;
  op: "add" | "delete" | "label";
  path?: string;
  label?: string;
}

export interface HarvestSkip {
  path: string;
  reason: string;
}

export interface Harvest {
  id: string;
  agent: string;
  // the profile the agent was spawned from; absent where it is not known
  profile?: string;
  legacy_origin?: string; // historical provenance
  // the harvest its working directory was made from; fresh, made from its
  // profile's source; neither, not recorded
  seed?: string;
  fresh?: boolean;
  checkout?: string;
  // the operator's name for it
  label?: string;
  tags: string[];
  requester: string;
  time: string;
  complete: boolean;
  files: HarvestFile[];
  bytes: number;
  skipped?: HarvestSkip[];
  skipped_total?: number;
  changes?: HarvestChange[];
}

export interface Rejected {
  channel: string;
  sender: string;
  // the name the platform showed for the sender, their own choosing; the id is who they are
  name?: string;
  kind: string;
  reason: string;
  first: string;
  last: string;
  count: number;
  // a stranger's content: shown as text, never acted on
  payload: string;
}

export const harvests = () => call<Harvest[]>("GET", "/v1/harvests");
// lineage lists the harvests of agents spawned from a profile, newest first:
// what a launch from it may start from (ADR-0089).
export const lineage = (launchProfile: string) => call<Harvest[]>("GET", `/v1/launch-profiles/${encodeURIComponent(launchProfile)}/harvests`);
export const harvest = (id: string) => call<Harvest>("GET", `/v1/harvests/${encodeURIComponent(id)}`);
export const deleteHarvest = (id: string) => call<void>("DELETE", `/v1/harvests/${encodeURIComponent(id)}`);
// A harvested file downloads; the node serves it as an attachment, never as a page.
export const harvestFileURL = (id: string, path: string) =>
  `/v1/harvests/${encodeURIComponent(id)}/file?${new URLSearchParams({ path })}`;
// harvestFileBytes reads a harvested file's bytes, for the page to show as
// text; it is never handed to the browser as a page.
export async function harvestFileBytes(id: string, path: string): Promise<ArrayBuffer> {
  const res = await fetch(harvestFileURL(id, path), { credentials: "same-origin", headers: { "X-Pao-UI": "1" } });
  await mustBeOK(res);
  return res.arrayBuffer();
}
export const rejected = () => call<Rejected[]>("GET", "/v1/inbound/rejected");

export interface WatchLine {
  // RFC 3339, empty when the entry has none
  time?: string;
  text: string;
  // the recent past, sent before the output that arrives after the watch began
  history?: boolean;
}


export interface TopicConfig {
  id: string;
  name: string;
}

export interface GroupConfig {
  id: string;
  name: string;
  members: string;
  topics?: TopicConfig[];
}

// A channel as the configuration holds it. Its credential is named, by a
// variable or one of the node's secrets; its value never passes through here.
export interface ChannelConfig {
  id: number;
  name: string;
  // the provider the channel is carried on, which holds its kind, credential and options
  provider: string;
  // owner is the subject the channel belongs to; target is its one conversation:
  // "private", a group's id, or "<group id>/<topic id>"
  owner: string;
  target: string;
  groups?: GroupConfig[];
}

// a token the owner posts as "/claim <token>" in the conversation, until expires (ADR-0083)
export interface ClaimToken {
  token: string;
  expires: string;
}

export interface CredentialStatus {
  resolves: boolean;
  problem?: string;
}

export interface ChannelConfigEntry extends ChannelConfig {
  managed: boolean;
  applied: boolean;
}

// A provider is defined in pao.yaml only; the UI lists it and changes nothing of it.
export interface Provider {
  name: string;
  kind: string;
  credential: CredentialStatus;
  // the channels it carries, by name
  channels?: string[];
}

export interface ChannelConfigList {
  managed_file: string;
  channels: ChannelConfigEntry[];
  restart_needed: boolean;
  providers: Provider[];
}

export const channelConfig = () => call<ChannelConfigList>("GET", "/v1/config/channels");
export const putChannel = (c: ChannelConfig) => call<void>("PUT", `/v1/config/channels/${encodeURIComponent(c.name)}`, c);
export const claimChannel = (c: ChannelConfig) =>
  call<ClaimToken>("POST", `/v1/config/channels/${encodeURIComponent(c.name)}/claim`, c);
export const deleteChannel = (name: string) => call<void>("DELETE", `/v1/config/channels/${encodeURIComponent(name)}`);

// Skills is the node's skills (ADR-0070): its own source, each person's, and
// what each local agent resolves to.
export interface Skills {
  node: SkillSource;
  users: SkillSource[];
  agents: AgentSkills[];
}

// SkillSource is one source; owner is the person keeping it, none for the
// node's. dir is empty when there is none; error is why it does not read.
export interface SkillSource {
  owner?: string;
  dir: string;
  skills: Skill[];
  error?: string;
}

export interface Skill {
  name: string;
  file: string;
  description: string;
  tags: string[];
}

// AgentSkills is what an agent resolves to: each skill from its user's own
// source ("user") or the node's ("node"), the names in neither, what was last
// delivered while it ran (null for nothing since start), whether an update is
// pending, and what the operator was last told.
export interface AgentSkills {
  agent: string;
  user?: string;
  instructions?: string;
  running: boolean;
  skills: { name: string; description: string; from: "user" | "node" }[];
  missing: string[];
  error?: string;
  delivered: string[] | null;
  // pending says what it resolves to now differs from what was last
  // delivered: a skill added, removed, or changed in its description or file.
  pending: boolean;
  problems: string[];
}

// Backend is a backend in use: the templates that run it, the agents on it
// and the profiles that spawn onto it.
export interface Backend {
  name: string;
  templates: { name: string; account?: string }[];
  agents: BackendAgent[];
  launchProfiles: string[];
}

// BackendAgent is an agent on a backend: its template (a configured agent
// here), the account it draws on, and for a
// temporary agent, its profile.
export interface BackendAgent {
  name: string;
  template?: string;
  account?: string;
  temporary: boolean;
  profile?: string;
  state: string;
}

// A person (a human subject) as the identity routes give it (ADR-0019,
// ADR-0022, ADR-0058 point 6, ADR-0068 point 2, ADR-0070 point 1).
export interface Person {
  name: string;
  created: string;
  operator?: boolean;
  // permission is the base channel, empty
  // for none chosen (ADR-0081)
  permission?: string;
  notification_channel?: string;
  permission_ask_channel?: string;
  // reaches is the channel pao reaches them on now: the chosen one, or the
  // first of theirs, privately
  reaches?: string;
  tags?: string[];
  // skills is the person's own skills source, empty for none
  skills?: string;
}

// SenderBinding ties a sender id on a provider to a person; the field
// "channel" holds the provider's name.
export interface SenderBinding {
  channel: string;
  sender: string;
  subject: string;
}

// Invitation is an outstanding invitation; secret is set only in the answer to
// issuing one, the one time it is shown.
export interface Invitation {
  id: string;
  subject: string;
  expires: string;
  secret?: string;
}

// Grant is one grant of the access matrix: "operator", "person:<name>" or
// "agent:<name>" given one agent or tool by name, or every one that carries a
// tag (ADR-0012).
export interface Grant {
  subject: string;
  kind: string;
  name?: string;
  tag?: string;
}

export interface GrantList {
  version: number;
  grants: Grant[];
}

const person = (name: string) => `/v1/identity/subjects/${encodeURIComponent(name)}`;

export const people = () => call<Person[]>("GET", "/v1/identity/subjects");
export const addPerson = (name: string) => call<void>("POST", "/v1/identity/subjects", { name });
export const removePerson = (name: string) => call<void>("DELETE", person(name));
export const setOperator = (name: string, operator: boolean) => call<void>("PUT", `${person(name)}/operator`, { operator });
export const setDeliveryChannel = (name: string, purpose: "notification" | "permission-ask", channel: string) =>
  call<void>("PUT", `${person(name)}/channels/${purpose}`, { channel });
export const setPermission = (name: string, channel: string) => call<void>("PUT", `${person(name)}/permission`, { channel });
export const changePersonTags = (name: string, add: string[], remove: string[]) =>
  call<{ tags: string[] }>("PATCH", `${person(name)}/tags`, { add, remove });
export const setPersonSkills = (name: string, skills: string) => call<void>("PUT", `${person(name)}/skills`, { skills });
export const senderBindings = () => call<SenderBinding[]>("GET", "/v1/identity/bindings");
export const bindSender = (b: SenderBinding) => call<void>("POST", "/v1/identity/bindings", b);
export const revokeSender = (b: SenderBinding) =>
  call<void>("DELETE", `/v1/identity/bindings?${new URLSearchParams({ channel: b.channel, sender: b.sender })}`);
export const invitations = () => call<Invitation[]>("GET", "/v1/identity/invitations");
export const invite = (subject: string, ttlSeconds = 0) =>
  call<Invitation>("POST", "/v1/identity/invitations", ttlSeconds ? { subject, ttl_seconds: ttlSeconds } : { subject });
export const revokeInvitation = (id: string) => call<void>("DELETE", `/v1/identity/invitations/${encodeURIComponent(id)}`);
export const grants = () => call<GrantList>("GET", "/v1/access/grants");
export const addGrant = (g: Grant) => call<{ changed: boolean }>("POST", "/v1/access/grants", g);
export const revokeGrant = (g: Grant) => {
  const q = new URLSearchParams({ subject: g.subject, kind: g.kind });
  if (g.name) q.set("name", g.name);
  if (g.tag) q.set("tag", g.tag);
  return call<{ changed: boolean }>("DELETE", `/v1/access/grants?${q}`);
};

// The text of a task an edit may change (ADR-0072 point 3): each field given
// replaces it.
export interface TaskEdit {
  title?: string;
  description?: string;
  done?: string;
  how?: string;
  // a draft's tags (ADR-0115 point 2)
  tags?: string[];
}

const taskPath = (id: string) => `/v1/tasks/${encodeURIComponent(id)}`;

export const changeAgentTags = (name: string, add: string[], remove: string[]) =>
  call<{ tags: string[]; mounts?: string[] }>("PATCH", `/v1/agents/${encodeURIComponent(name)}/tags`, { add, remove });
// setAgentMode sets an agent's own permission mode, from its next call
// (ADR-0094 point 6).
export const setAgentMode = (name: string, mode: string) =>
  call<AgentMode>("PUT", `/v1/agents/${encodeURIComponent(name)}/mode`, { mode });
export const commentTask = (id: string, comment: string) => call<Task>("POST", `${taskPath(id)}/comment`, { comment });
export const editTask = (id: string, edit: TaskEdit) => call<Task>("PATCH", taskPath(id), edit);
export const releaseTask = (id: string, reason: string) => call<Task>("POST", `${taskPath(id)}/release`, { reason });

// A command as the gate splits it (ADR-0063 point 3): the components a
// remembered approval allows exactly.
export interface Command {
  host?: string;
  user?: string;
  hops?: { host: string; user?: string; port?: string }[];
  sudo?: boolean;
  sudo_user?: string;
  via?: { name: string; args?: string[] }[];
  env?: { name: string; value: string }[];
  binary: string;
  script?: string;
  args?: string[];
  redirects?: { fd?: string; op: string; target: string }[];
}

// Remembered is an approval answered "always": the tool, and the input it
// allows (input, when match allows exactly one) or the one command.
export interface Remembered {
  tool: string;
  match?: string;
  input?: string;
  command?: Command;
  scope?: Scope;
}

export const remembered = () => call<{ rules: Remembered[] }>("GET", "/v1/policy/remembered");
export const forget = (r: Remembered) => {
  const q = new URLSearchParams({ tool: r.tool });
  if (r.command) {
    q.set("command", JSON.stringify(r.command));
    if (r.scope) q.set("scope", r.scope);
  } else q.set("match", r.match ?? "");
  return call<{ changed: boolean }>("DELETE", `/v1/policy/remembered?${q}`);
};

export interface UpdateStatus {
  version: string;
  auto: boolean;
  pin?: string;
  unavailable?: string;
  latest?: string;
  newer: boolean;
}

export const updateStatus = () => call<UpdateStatus>("GET", "/v1/node/update");
export const checkUpdate = () => call<UpdateStatus>("POST", "/v1/node/update/check");
export const installUpdate = (tag: string) => call<void>("POST", "/v1/node/update/install", { tag });
