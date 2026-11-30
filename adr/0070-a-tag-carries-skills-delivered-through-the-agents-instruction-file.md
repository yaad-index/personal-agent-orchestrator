# ADR 0070: A tag carries skills, delivered through the agent's instruction file

**Status:** Accepted (2026-11-30); point 3 corrected the same day: a node starting does not refuse an agent for a missing skill or an unreadable index.

**Builds on:** 0044 point 2 (a skill is something a tag carries, pao-provided and not one of the host-user context categories), 0065 (tags are bundles; templates and instances), 0068 (a user carries tags; a launch is bounded by them; runtime tag changes; refusal when accepted), 0025 and 0033 (what an agent's backend loads: its working directory's instructions, never the node user's skills), 0006 (temporary agents and their working directories), 0061 point 3 (an automated notice carries a label), 0069 point 2 (a setting that its template cannot serve is refused when it is accepted). **Amends:** 0065 point 1 (a bundle may also hold skills). **Supersedes:** nothing.

## Context

0044 point 2 named a skill as one of the things a tag carries: an instruction or knowledge file for the capability, provided by pao rather than read from the node user's own environment. 0065 made a tag a bundle of tools, command grants and their rules, and 0068 bounded who may give a tag. Neither said where a skill comes from, how a tag names one, or how an agent comes to read it. Today a bundle carries tools and rules only, so an agent that is given a capability gets the tools for it but none of the know-how written for using them.

The backend's own skills mechanism is not the way in. 0025 and 0033 start every backend with the node user's skills shut out, and for Claude Code that shuts out a working directory's own skills too (0025, Consequences). What every backend does load is its working directory's instruction file. That is the file an agent reads at the start of a session.

Skills are also not node configuration. A person writes and keeps their own skills, as a set of files with a catalogue of what each one is for, and wants their agents to see the ones that fit each agent's tags. Copying a whole skill into every agent's instructions costs context on every turn. Listing each skill by name and purpose, and letting the agent read a full one when it needs it, costs a line per skill.

## Decision

1. **Skills come from two layers of source: the node's, and a user's own.** A skills source is a directory on the node that holds skill files and, at its root, an index: a YAML file named `index.yaml` with one list, `skills`. Each entry in it is a skill with:
   - a **name**: lowercase letters, digits and hyphens, unique within the index;
   - a **file**: a path relative to the source, inside it, naming a regular file, never a link;
   - a **description**: one line of plain text, saying what the skill is for and when to read it. It may not hold `<!--` or `-->`.

   An index that breaks any of these rules is refused whole, never used in part. A skill is one file. Whoever keeps a source creates the directory and the index and keeps them current. pao reads them and never writes to them.

   There are two layers:
   - **the global source**, the node's own, the base every agent draws on;
   - **a user's source**, which a user may also keep, set on the user's record.

   Both are set through the operator's surface only, as a user's tags are (0068 point 7): a source points pao at files on the node, and only the operator decides which.

2. **A tag names the skills it carries.** A tag's definition (0065 point 1) may list skill names alongside its tools and rules. That list is the only binding between tags and skills: a skill file does not name tags, and the index does not name tags. A skill name is looked up for the agent that carries the tag, one name at a time:
   - **for an agent with a `user:` who keeps a source**, first in that user's source, and only where the name is not there, in the global source. A user's skill overrides the global skill of the same name, for that user's agents only, and every other skill is the global one;
   - **for an agent with no `user:`** (the governor, a shared agent, a temporary agent spawned without one), **or whose user keeps no source**, in the global source only.

   So each skill an agent gets comes from exactly one layer, and which one is decided per skill. A user can override a global skill but not suppress it: a name the user's source lacks always falls back to the global one.

   A skill confers no tool, grant or access. It is text the agent reads. Everything the agent does with it still goes through its grants and the gate (0004). On a human subject a tag's skills mean nothing, as 0044 point 5 says of all agent-run material.

3. **A template names its backend's instruction file.** A template may name the file, relative to the working directory, that its backend reads as instructions at the start of a session. For Claude Code that is `CLAUDE.md`. Another backend names its own. An agent whose tags carry any skill, on a template that names no instruction file, is refused when it is loaded, saved through the UI, or accepted as a recipe. Where a skill name it carries is in neither its user's source nor the global source, or a source it needs has an index that is not valid, it is refused when it is saved through the UI, accepted as a recipe, or checked with the node's configuration check. A node starting does not refuse an agent for either: it starts the agent with what was last delivered to it and tells the operator (point 7), since a source is edited outside pao and a change made while the node was down must not keep it down. These are the same accept-time refusals as 0068 point 8 and 0069 point 2.

4. **pao delivers an agent's skills into its working directory, as an index the agent reads and files it opens on demand.** For an agent, pao takes the skills of all its tags: an instance's own tags and its template's floor (0068 point 5), or for a one-off its template's floor and its task's tags (0068 point 6). A skill several tags carry is delivered once. Then pao does two things:
   - **It copies each skill's file into a skills directory in the working directory.** The directory is `.pao/skills/`, fixed, one file per skill, named after the skill. pao owns it wholly: after a delivery it holds exactly the agent's skills, and anything else in it is removed. If the directory, or `.pao`, is a link, pao refuses to write there.
   - **It writes an index of those skills into a managed block of the instruction file** (point 5). For each skill, in order of name, the block holds its name, its description, and the path of its copy. The block opens with one sentence telling the agent to read a skill's file when its description fits the work at hand.

   The agent reads the block with the rest of its instructions, sees what skills it has, and opens a full skill only when it needs one. The backend's own skills mechanism stays shut (0025, 0033). An agent whose tags carry no skills gets no block and no skills directory, and any that a past delivery left are removed.

5. **pao owns one delimited block of the instruction file, and nothing else in it.**
   - **The delimiters** are two lines, `<!-- pao:skills:begin -->` and `<!-- pao:skills:end -->`. Under the opening line is a line saying the block is written by pao and that edits inside it are replaced.
   - **Rewriting:**
     - With exactly one opening line followed by exactly one closing line, pao replaces what is between them.
     - With neither, pao appends the block at the end of the file, after a blank line. If there is no file, pao creates it holding the block alone.
     - With anything else (one without the other, two of either, a closing line first), pao does not write the file. It still updates the skills directory, and tells the operator once until the file changes.
   - **Removing:** where the agent has no skills, pao removes the block and the blank line it added before it.
   - **What pao never changes:** pao writes only when the file's content would change, so a refresh that finds nothing new leaves the file untouched. It writes by replacing the file whole, keeping its permissions. It never changes a byte outside the block.
   - **Descriptions:** a description can hold neither delimiter, nor the start or end of any comment (point 1), so a description can never end the block early.

6. **pao refreshes an agent's skills when anything they come from changes.** It does so:
   - when the agent starts, before its backend is launched, so the first session already sees them;
   - when the agent's tags change at runtime (0068 point 7);
   - when a tag's definition changes the skills it lists;
   - when a source the agent's skills come from changes.

   pao notices a change to a source by re-reading its index and the files it names at an interval, and comparing their contents with what it last delivered. An implementation may also watch the files, but the interval is what the rule relies on.

   When a running agent's delivered skills change, by a skill added, removed or updated, pao sends it one automated notice carrying the notice label (0061 point 3). The notice names what changed and says the list in its instruction file is current. A backend reads its instruction file only at its own moments, so without the notice the agent might not know until its next session.

7. **A source that changes underneath an agent is followed skill by skill, and a broken one freezes.** Each refresh looks every skill name up again across both layers (point 2), so:
   - **a skill leaves the user's source but the global source has it:** the agent gets the global skill in its place at the next refresh;
   - **a skill the global source gains, or changes, that the user's source does not override:** it reaches the user's agents as it reaches every other agent;
   - **a skill leaves every layer the agent looks in:** pao removes it from the agent, delivers the rest, and tells the operator once;
   - **an index stops being valid:** pao cannot tell which layer any name now resolves in for the agents that look in it, since an override may have been added or removed. So for each such agent it changes nothing at all, adding, updating and removing nothing, and tells the operator once until the index changes again. A broken user's source freezes that user's agents; a broken global source freezes every agent with skills.

   A skill is never kept once it is known to be gone from every layer, and a broken index is never read as an empty one, which would strip agents of their skills or quietly swap a user's version for the global one.

8. **An agent gets its own tags' skills and no others.** Delivery follows the agent's effective tags and nothing else, so it widens nothing 0068 bounds. A tag added at runtime brings its skills at the next refresh, and a tag taken away takes them out. Removing a skill removes its file and its line, so the agent cannot open it again. What the agent already read stays in its context until its next compaction or restart. pao cannot take that back and does not claim to. A user's own source changes only the text of the skills their agents already carry by tag, never which skills they carry: an override replaces a global skill of the same name, and a skill in a user's source that no tag of the agent names is not delivered. Only the operator sets the global source or a user's, and a tag's skills are part of its definition, so no agent chooses its own skills.

## What this ADR deliberately does NOT decide

- The configuration keys: the global source, the source on a user's record, the skills list on a tag, and the instruction file on a template.
- Whether a user may suppress a global skill for their agents, rather than only override it. Here a name the user's source lacks always falls back to the global one.
- Whether a skill's line in the managed block says which layer it came from.
- Fields an index entry may carry beyond those of point 1.
- The bounds on a skill file's size, on a description's length, and on the number of skills an agent may carry.
- The refresh interval of point 6.
- The wording of the managed block's opening sentence and of the notice to a running agent.
- A skill made of several files, such as a skill with scripts beside it. A skill is one file here.
- Whether pao may fetch a source from a remote repository. Here a source is a directory the user keeps on the node.
- What a temporary agent's harvest (0006 point 4) does with the skills directory and the managed block.
- The UI page for a tag's skills, and whether it lists a source's index to choose from.

## Consequences

- A tag finally carries the know-how for its tools as well as the tools, and an agent's tags say both what it can call and what it has been told about it.
- The context cost of a skill is a line until the agent opens it, so an agent may carry many skills without paying for each one on every turn.
- The node keeps one base of skills for everyone. A person keeps only the skills they want to differ, with one index to maintain, and inherits the rest. pao copies only what each agent's tags carry.
- pao writes into the agent's working directory, a file it does not otherwise own. The block is delimited, rewritten only when it changes, and left alone when its delimiters are not what pao wrote, so a person's own instructions there are never lost.
- A working directory under version control shows the block and `.pao/` as changes. A template may name an instruction file that the repository ignores, and the user may ignore `.pao/`. pao does not edit ignore files.
- A skill a user's source loses falls back to the global one, and a skill gone from every layer is taken from the agents that carried it, at the next refresh. A broken index freezes the agents that look in it instead of emptying or re-resolving their skills, and the operator is told in each case.
