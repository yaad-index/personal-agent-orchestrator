# ADR 0090: What only reads runs unasked: plain calls of known readers, a web search, a fetch of the web

**Status:** Proposed (2026-12-09)

**Builds on:** 0004, 0063, 0085. **Amends:** 0063 point 10 (a risk level never admits a shell command: a line of plain calls of known readers is a read). **Supersedes:** nothing.

## Context

ADR-0004 lets an action the policy classes as a read run unasked, and the builtin rules class the backend's file-reading tools so. A shell command is admitted only by a component rule naming it exactly (ADR-0063 point 10), and the web tools have no rule at all. So an agent with no task behind it is asked about every `ls`, `cd`, `grep` and web search it makes. Approving each in turn makes an interactive agent unusable for ordinary work, and an "always" keyed on the exact command (ADR-0063 point 7) rarely matches the next one.

A program that only reads its input and prints is no more than the file-reading tools already allowed unasked. What sets a shell call apart is everything around the program: a redirection that writes a file, a wrapper or escalation that changes how it runs, an environment that changes what it loads, another host, and the options of a few programs that write or run something by themselves.

## Decision

1. **A shell line of plain calls of known readers is a read.**
   - Every command the line runs, as the parser of ADR-0063 point 3 splits it, must be a plain call of a reader:
     - run on this node, by its name, not a path;
     - not under `sudo`, a wrapper such as `timeout` or `nice`, or an environment assignment;
     - running no script;
     - redirected only from a file or the line itself (`<`, a here-document or here-string), into nowhere (`>/dev/null`, `2>/dev/null`, `&>/dev/null`), or from one stream to another (`2>&1`).
   - The readers are `ls`, `cat`, `head`, `tail`, `wc`, `stat`, `file`, `du`, `df`, `tree`, `realpath`, `readlink`, `basename`, `dirname`, `pwd`, `grep`, `rg`, `fd`, `find`, `which`, `type`, `whereis`, `sort`, `uniq`, `cut`, `tr`, `nl`, `tac`, `column`, `diff`, `comm`, `jq`, `date`, `whoami`, `id`, `uname`, `hostname`, `uptime`, `free`, `ps`, `printenv`, `echo` and `printf`, and `cd`, which only moves.
   - Not among them, since each writes, runs another program or reaches the network in its ordinary use: `sed`, `awk`, `env`, `xargs`, `sudo`, `git`, `tee`, `curl`, `wget`, `ip`.
   - Chains and pipes of readers are reads: each command is checked on its own (ADR-0063 point 4).
   - A line the parser refuses (a variable, a substitution, an unquoted glob, a loop) is not, as before.

2. **A reader that can write or run admits only the options pao lists for it.**
   - For `find`, `fd`, `rg`, `sort`, `uniq`, `tree`, `file`, `date`, `hostname` and `printf`, an option is admitted only when it is listed. Anything else, an option a later version adds included, makes the line more than a read.
   - Long options are matched exactly, never cut short. Short ones may be clustered, and one taking a value ends its cluster or takes the next argument.
   - What the lists leave out, so that the line is asked about:
     - `find`: `-delete`, `-exec`, `-execdir`, `-ok`, `-okdir`, `-fprint`, `-fprint0`, `-fprintf`, `-fls`;
     - `fd`: `-x`, `--exec`, `-X`, `--exec-batch`, `--batch-size`;
     - `rg`: `--pre`, `--hostname-bin`, `-z`/`--search-zip`;
     - `sort`: `-o`/`--output`, `-T`/`--temporary-directory`, `--compress-program`;
     - `uniq`: a second positional argument, the file it writes;
     - `tree`: `-o`, and `-R`, which writes a file into each directory;
     - `file`: `-C`/`--compile`, `-p`/`--preserve-date`, `-z`/`-Z`, `-S`/`--no-sandbox`;
     - `date`: `-s`/`--set`, and a positional argument other than one `+FORMAT`;
     - `hostname`: `-F`/`--file`, `-b`/`--boot`, and a positional argument;
     - `printf`: `-v`, which sets a variable.
   - The other readers have no option that writes or runs, and admit any arguments.
   - So the lists are complete when every option they hold only reads; what they leave out needs no list.

3. **A web search and a fetch of the web are reads.** The builtin rules class `WebSearch` and `WebFetch` as reads.

4. **A fetch of this host or its network is not a read of the web.**
   - A fetch runs unasked only when its URL is http or https and every address its host has is on the web.
   - These go to the gate as any other action, with the reason beside the question:
     - an address of this host, a private, link-local, carrier-grade NAT or reserved network, `0.0.0.0/8` included;
     - a host that names one of those addresses, or can't be looked up;
     - any other scheme.
   - The look-up is pao's, when it decides. A name whose address changes between that look-up and the backend's own fetch is not caught: pao doesn't make the fetch.

5. **The node decides, as for any read.**
   - All of it holds only where reads run unasked: `read` is in `gate.auto_allow`, as it is by default.
   - A deny or ask rule, and a task's refused standing authorization, come first, as for any action. A node that wants a class asked keeps an ask rule on it, such as `{"tool": "WebFetch", "effect": "ask"}`.

## Consequences

- An interactive agent looks around, searches and reads the web without a question, and the gate asks about what writes, runs, escalates, leaves the node through a shell or reaches the node's own network.
- A shell read reaches what the file-reading tools already reach unasked: any file the node's user may read, the agent's own and others' alike. This ADR doesn't widen that; it no longer asks about it through the shell.
- A fetch of the web carries whatever the agent puts in its URL off the node without a question. This is the price of letting it read the web; a node that won't pay it keeps fetches asked with an ask rule.
- A new option of a dual-use reader is asked about until it is listed, so the lists may need to grow as those programs do.
