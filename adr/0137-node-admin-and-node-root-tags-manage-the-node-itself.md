# ADR 0137: Two tags let an agent manage the node itself — node-admin for its configuration, node-root for its keys

**Status:** Proposed

**Builds on:** 0044 (the tag is the single capability primitive), 0065 (profiles are templates, agents are instances, a tag is a capability bundle), 0133 (one configuration folder of text files, with one writer, `config.Store`, that checks a change and refuses it before writing), 0135 (a git-sourced configuration folder, which `pao config sync` refuses to move while it has uncommitted tracked changes), 0114 (a tag carries its danger groups and mode), 0131 (each pao instance runs independently), 0073 (a task-admin agent may ask to make the operator's tasks and triggers, each act approved at the gate), 0004 as kept by 0130 (the gate), 0105/0106 (the permission model: an action has a danger level, the mode decides what the gate does with it), 0074/0063 (one exec tool, authorized by a tag naming its hosts and command scopes), 0051 (agents outlive a pao restart), 0037 (a task's secret leaves nothing in the harness's record), 0097 (confinement is the security fence), 0049 (secrets and the egress proxy). **Amends:** nothing. **Supersedes:** nothing.

## Context

Everything a node is set up with — its profiles, its tags, its triggers, its channels, its accounts, its secrets, its access grants, and the gate's own rules — is changed today only by the operator, by hand in the configuration folder (0133) or through the management surface. An agent cannot change any of it. So keeping a node running and current (deploying a new build, restarting it, adding a profile, moving a danger group, granting a tag) is work only the operator does, by hand, at the machine.

The goal of the system is that agents run unattended and the operator coordinates from chat. Node upkeep is the last large piece still outside that: the operator wants an agent they talk to be able to update the node, change its configuration and settings, and restart it, the same way a task-admin agent (0073) can already be asked to make the operator's tasks and triggers.

That power is not uniform. Changing a profile is ordinary upkeep. Changing a secret, an access grant, or the gate's own rules is different in kind: those are the things that, once an agent may write them, let it hand itself any capability, read any credential, or rewrite the rules that govern it. The operator wants both to be possible but wants them separated, so an agent can be trusted with upkeep without being trusted with the keys.

## Decision

1. **Two capability tags (0044) govern managing the node itself, one a strict superset of the other.**
   - **`node-admin`** lets an agent ask to change the node's *configuration*: profiles, tags (bundles), triggers, channels, accounts, and any non-secret node setting; and to **restart** the node and **update** its build (point 4).
   - **`node-root`** lets an agent ask to do all of the above **and** to change the node's *keys*: secret entries, access grants, and the gate's own danger groups, levels and modes (the permission model of 0105/0106).

   **A change that touches a protected setting needs `node-root`, whichever editor carries it.** A tag (bundle) holds its danger `groups` and its permission `mode` (0114), and the bundles also say which tags carry the tools of this ADR. So a change to a tag's `groups` or `mode`, or to which tags carry `node-admin` or `node-root` tools, is a `node-root` change even when it is made by editing a tag, a profile or any other configuration surface `node-admin` may write. This holds for an addition, an edit and a removal alike, including a removal made by replacing a whole entry. The tier is decided by what the change does to the configuration, compared before and after, not by which tool wrote it, so the same change never falls under both tiers.

   `node-root` is a superset: an agent carrying it needs no `node-admin` as well. The operator grants whichever fits an agent, and `node-root` is the one handed out rarely. Neither tag is required for anything; a node whose agents carry neither behaves exactly as before.

   **The boundary between what is code and what is configuration is the point of this ADR.** The *tool surface* — the acts of point 4 and the tools that write each configuration surface — is pao code, built once and shipped. The two *tags* are configuration: bundles in the node's configuration folder (0133), each naming the tools it carries (0044, 0065), that the operator writes and grants. Adding a tag, renaming it, or granting it to an agent is an operator act against the configuration, needing no release and no code. This ADR decides the code half (what tools exist, what they may do, how they are gated); the tags are left to the operator to compose from them, as every capability is.

2. **What an agent makes this way is checked as the operator's own change, and every act goes to the gate.** As with a task-admin agent's acts (0073), the capability is the right to *ask*; the operator lends the change by answering. Each kind of change is its own action at the gate (0004 as kept by 0130), apart from every other, so an answer or an "always" for one never covers another. The gate's request carries the whole of the change — what is being written, and for a replacement, the earlier value beside the new one — so the operator answering has read all of it. An unanswered question refuses the act and the agent is told so. A change applies only once allowed.

3. **Each act carries a danger level, and the mode decides what the gate does with it (0105/0106).** Managing the node is not special-cased; it is expressed in the same danger-group model the operator already owns. The shipped defaults place node configuration changes and restart/update at a level that asks under the present mode, and place the `node-root` changes (secrets, grants, gate rules) at the highest level. The operator tunes these like any other group. There is no "this always asks" hardcoded beside the model, and no path that bypasses it.

4. **Restart and update are capabilities of `node-admin`, surfaced as the node's own acts.** A restart is safe to offer because agents outlive a pao restart (0051). Updating the build (pulling a release, verifying it, swapping it, restarting, and rolling back if it does not come up) is the agent-driven form of the self-update the operator already wants from the UI; it reuses that path where it exists. Whether each is a dedicated tool or a scoped exec binding (0074) is left to the build (see "What this ADR deliberately does NOT decide").

5. **`node-root` can rewrite the rules that govern it, and this is intended, with the fence named.** Because `node-root` includes the gate's own rules, an agent carrying it can, in one approved act, lower the danger of its later acts and then act without being asked. This is the deliberate meaning of the tag: an agent carrying `node-root` is trusted as the operator is, and the gate is a control it answers to rather than a wall that contains it. The wall for an agent that reads untrusted input remains OS confinement (0097), which the danger model never claimed to be. `node-root` is therefore granted only to an agent whose input the operator trusts.

6. **A secret's value is still never written where an agent can read it (0037, 0049).** `node-root` may manage secret *entries* — their name, the tags that carry them, and where they inject (hosts and environment variable). Whether `node-root` may also set a secret's *value*, and so necessarily have that value pass through its own transcript, is **not** settled here (see "What this ADR deliberately does NOT decide"): the no-transcript guarantee of 0037 is exactly what that would cross, and the choice is the operator's to make with that cost in view. Until it is settled, a value is set by the operator out of band, as today.

7. **The gate's log records who made each change and whether the operator answered or a rule allowed it**, as 0073 point 6 does for tasks, so a change an "always" allowed unseen is still told to the operator: the operator is told of what was made, as for a change someone else made to the operator's task (0061). A replaced value is kept in the log, so nothing is lost.

8. **Every configuration act is a change through `config.Store` (0133 point 4), and nothing else writes the folder.** An allowed act becomes a store method call: the store applies it to a candidate, runs the full load check, refuses before writing if that fails (the agent is told why), and writes only the file the change names. A change to a reloadable setting takes effect when the store swaps it in. A change to a restart-only setting (`Bindings` and `Accounts`, 0133 point 5) is only written; the agent is told "written, takes effect at next restart", and the restart is a separate act at the gate (point 4), so allowing the write never also allows the restart.

9. **On a git-sourced folder (0135), an agent's configuration act is refused until the open choice below is settled.** A write there leaves the folder with uncommitted tracked changes, and `pao config sync` then refuses to move it (0135 point 2), so one agent change would silently block the next sync. Until it is decided whether such a change is committed for the agent, refused, or allowed only on a folder that is not git-sourced, the store refuses the act on a git-sourced folder and the agent is told the change belongs in the repository. Restart and update are not configuration writes and are not refused by this point.

## What this ADR deliberately does NOT decide

- The two tags' final names, and the action names, tool names, commands and API shape of every act (creating a profile, moving a danger group, granting a tag, restarting, updating). As in 0073, the shape is the build's.
- **Whether `node-root` may set a secret's value** (point 6), given that doing so puts the value in the agent's transcript against 0037. This is the sharpest open choice and is the operator's.
- Whether `node-admin` may write **call triggers**, whose key is shown once to whoever sets them (0073 point 3 keeps these from a task-admin agent for that reason); the same concern applies here and is left open.
- Whether an agent may manage **another, independent pao instance** (0131). This ADR covers only the instance the agent runs on.
- **What happens to an agent's change on a git-sourced folder** (point 9): committed for the agent, refused, or allowed only on a folder that is not git-sourced. Until it is settled, the act is refused there.
- How the management UI shows these changes and their maker.
- The exact default danger level and group for each act (point 3 names the intent, not the numbers).
- Rollback policy detail for an update (start-failure versus health-probe), inherited from the self-update work.

## Alternatives considered

- **One tag for all of it.** Simpler, but it forces the operator to choose between an agent that cannot do upkeep and one that holds the keys to the whole node. The split is the point of the request: upkeep without the keys.
- **A bounded-only tag, no full tier.** Safer, but the operator asked for an agent that can manage the node as they do, the keys included. Withholding the full tier would refuse the stated goal; the split delivers it while keeping it a separate, rarely-granted grant.
- **Let the tags allow their acts without asking.** It would be less to answer, but it would lend the whole node to an agent's text unseen. The gate and the danger model (point 3) already let the operator choose exactly that in policy if they want it; it is not this ADR's to impose.
- **A separate approval queue instead of the gate.** A second approval path beside the gate, with its own rules and its own way to be skipped. The gate already asks, remembers an "always", and refuses on timeout, where the operator already answers.

## Consequences

The operator can hand node upkeep to an agent they talk to: "deploy the new build", "add a reviewer profile", "grant that agent the home tag", answered in one gate question, without going to the machine. Upkeep (`node-admin`) and the keys (`node-root`) are separate grants, so an agent can be trusted with the first without the second, and the dangerous tag is handed out rarely.

The cost is that an agent's text can now become a change to the node, up to and including the gate's own rules under `node-root`. The danger model keeps each act in front of the operator unless the operator chose otherwise, the log records every change and its maker, and OS confinement (0097) remains the fence for any agent reading untrusted input. The secret-value question (point 6) is the one place where the request and the no-transcript guarantee (0037) genuinely pull against each other, and it is left for the operator to decide with the cost named rather than resolved quietly here.
