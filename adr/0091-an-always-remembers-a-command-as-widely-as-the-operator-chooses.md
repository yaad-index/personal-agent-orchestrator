# ADR 0091: An "always" remembers a command exactly, or with any arguments, as the operator chooses

**Status:** Proposed (2026-12-09)

**Builds on:** 0004, 0063, 0064. **Amends:** 0063 point 7 (the writeback key of an "always" on a non-script command: its canonical component form, or that form with no arguments). **Supersedes:** nothing.

## Context

An operator's "always" on a command is written back as a rule that allows exactly that command, every component equal, its arguments included (ADR-0063 point 7). An agent rarely runs the same command twice with the same arguments: `make test` and `make build`, `cat a.txt` and `cat b.txt`. So an "always" for a command it runs with varying arguments is asked again the next time, and in practice never stops the questions.

How widely a command can safely be remembered depends on the command. `make` with any arguments is one thing; `git` with any arguments includes `git push --force`. pao cannot tell which from the command alone, so the operator says, as they answer.

## Decision

1. **An "always" on a command has a scope, which the operator chooses as they answer.**
   - **exactly this**: the command as it is, its arguments included. This is what "always" alone remembers, as before.
   - **any**: the command with any arguments.
   - There is no scope between them, such as the command with its options and any other arguments. Nothing in a command's words says which of them is its subcommand: an option can come before it (`git --no-pager log`) and take a value (`git -C dir log`). So such a scope on `git log` could cover `git push`, and only a grammar of each program could tell, which pao does not have and could never complete. An "any" says plainly what it covers.
   - The scope is given in chat as `/pao always <question> any`, on the local API as the decision's `scope`, from the UI's buttons, and carried to the node that asked over the mesh.

2. **A scope widens only the arguments.**
   - Every other component of the command is remembered exactly, as before: the program as written, the host and login user, sudo and as whom, the wrappers, the environment assignments, the redirections, and a script's hash.
   - So `make test` remembered with any arguments covers `make build`, and not `make test > out`, `sudo make test` or `/usr/bin/make test`.
   - A command whose bytes nothing fixes (one named by its path, a script on a host, ADR-0063 point 7) is still never remembered, at any scope.

3. **The rule keeps what its scope covers.**
   - A rule remembered with any keeps no arguments.
   - What the list of remembered approvals shows is then what the rule allows, with its scope beside it.
   - Taking back an approval names its scope, so the same command remembered exactly and with any arguments is two approvals, taken back one at a time.
   - A rule as wide that already covers a command makes a narrower "always" for it add nothing.

4. **The question says what a wider "always" covers.**
   - A question about commands that may be remembered names their programs beside the answers: "remember make with any arguments".
   - Chat and the UI offer a button for any arguments beside "always".
   - An answer with a scope to a question about anything but a command allows it this once, and says so: only a command is remembered with a scope.

## Consequences

- The operator can stop the questions about a program they trust, in one answer, without trusting more of the command than its arguments.
- "Always" alone stays exactly as narrow as before, so a node that never uses a scope behaves as it did.
- The operator now weighs the program as they answer. "Any" on a program with powerful subcommands (`git`, `npm`, `go`) covers all of them, `git push` and `npm publish` included, so the question names the program it would remember. A program pao never follows into, such as `docker` or `kubectl`, is never remembered at all (ADR-0063 point 5).
- A node from before this change, asked over the mesh, ignores a scope and remembers exactly: narrower, never wider.
