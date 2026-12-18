# ADR 0109: A secret's tag is its access — any agent carrying it gets the secret, with no exceptions

**Status:** Accepted (2026-12-18)

**Builds on:** 0044 (a secret's tag grants the right to resolve it), 0049 (credential injection: the agent holds a placeholder, the real value is filled at egress), 0037 (a task's secret), 0036 point 3 and 0107 (a task routes by its tags to a running agent or a one-off), 0068 point 7 (an agent's tags). **Amends:** 0037 (drops the secret-forces-a-one-off rule) and 0049 (its placeholder-and-egress-substitution applies to any agent that carries a secret's tag, not only a confined one). **Supersedes:** nothing.

## Context

The secret model had grown a pile of special cases: a task that named a secret was forced onto a one-off (0037); the injected placeholder and the egress substitution were wired to a per-agent proxy that only a confined agent gets, so standing or ask-mode agents could not hold an injected secret; a file-held secret was materialized only at spawn; a tag granted after launch needed a relaunch. Stacked together these blocked the one thing the operator asked for: a task whose tags a running agent carries is delivered to that agent (0036 point 3).

The operator's decision is to remove the special cases, not to add more. A secret's tag already *is* the grant to resolve that secret (0044), and the raw value never reaches the agent in any case: it is a placeholder in the agent's environment, and pao swaps in the real value only at the egress boundary (0049). So the rule should be exactly that and nothing more. Whoever carries the tag has the access; a one-off is not more trustworthy than a standing agent (the raw value is withheld from both, so neither can leak it), it is merely ephemeral, and that ephemerality is not a protection the operator needs here.

## Decision

1. **A secret's tag gives its holder the secret, uniformly.** Any agent that carries a secret's tag, standing or one-off, in any permission mode, gets the secret. The form follows the secret's type: a placeholder environment variable that pao substitutes for the real value at the egress boundary (0049), on requests to the secret's own hosts only, when the secret declares HTTPS inject hosts; or the actual value delivered to the agent when the secret cannot be swapped there (a file such as an ssh key, a value typed into a CLI, a value sent in a request body). Either way, carrying the tag is the access, and no secret is withheld from a tag-holder. There is no further condition: no confinement requirement, no one-off requirement, no relaunch.

2. **A secret task routes by its tags like any task.** A task that names a secret is dispatched by its tags (0036 point 3, 0107): to a running agent that carries the secret's tag and the task's tags, picked as any task is (first free match), or to a one-off when none does. The secret never forces a one-off; the one-off is only the ordinary fallback when nothing running carries the tag.

3. **For an injected (HTTPS) secret the placeholder-and-egress swap is the whole protection, and it holds for every agent.** For that kind the agent's process, transcript and logs hold only the placeholder, the real value lives only at the egress boundary and is scrubbed from what returns (0049), and this holds for a standing agent exactly as for a one-off. A hostless (file) secret the agent necessarily holds as its actual value, standing or one-off alike (the W1 cost), so there too a one-off is no safer. Either way a one-off adds nothing a tag-holding standing agent lacks, which is why 0037's secret-forces-a-one-off rule is dropped. Per-run resolution, no standing value in the task or on a channel (0037 point 3), still holds for the injected kind.

4. **This extends the injection mechanism to every tag-holder.** Making point 1 true with no exceptions requires that pao's egress substitution reach any agent that carries a secret's tag, not only a confined agent behind its own proxy as 0049 built it. The mechanism to do that (routing every such agent's egress through the substituting boundary, and materializing a file-held secret's actual value in a file kept in step with the agent's tags) is pao's to build; this ADR fixes the behaviour, and the implementation must deliver it without reintroducing a carve-out. If a hard constraint makes a truly universal swap impossible, that constraint is brought back to the operator as its own decision, not shipped as a silent exception.

## Resolved while implementing (2026-12-18), each toward the uniform rule with no carve-out

- **Delivery follows the secret's type, never withholds it (his call, reversing the earlier lean).** A secret that declares HTTPS inject hosts is delivered as a placeholder swapped at egress; a secret that cannot be swapped there (file-held: an ssh key, a CLI password, a request-body value) is delivered to the agent as its actual value, through the existing per-agent file/env mechanism, gated by the same tag check read fresh. No secret is refused for lacking hosts and none is withheld from a tag-holder. Honest cost: the actual-value kind means the agent holds the raw secret with no placeholder shielding it, unavoidable for those types; the HTTPS-token kind keeps the placeholder. (W1)
- **An unconfined agent is not forced through the proxy.** It reaches the substituting proxy through `HTTPS_PROXY`; if it bypasses, the placeholder goes out raw, which leaks nothing. The residual, a same-uid process using the proxy plus the placeholder to get the real value, is accepted, because same-uid code already reaches pao's state. Confinement is not forced on every agent (that would be a separate, larger change). (W2)
- **Every agent's https, model calls included, routes through its pao proxy**, so an agent depends on pao's proxy exactly as a confined agent already does; the proxy rebinds the same loopback port on restart so a running agent reconnects without a relaunch, and the operator is warned if the port was taken. (W3)

## What this ADR deliberately does NOT decide

- Whether a standing agent *should* be granted a secret's tag: that stays the operator's choice (0044, 0068 point 7). This ADR only settles that an agent which holds the tag has the secret, with nothing else in the way.
- The exact egress plumbing that makes the swap universal, which is the implementation's to choose, so long as it adds no exception.
- The data-source round-trip and memory treatment of a secret run, which stay keyed to whether a run resolved a secret (0042 point 5, 0043 point 4).

## Consequences

- The plain tag-match works for secret tasks with no special cases: a task whose tags a running agent carries runs on that agent, secret or not, and a one-off is only the fallback.
- The rule is one sentence the operator can hold: carry the tag, have the secret (a placeholder swapped at egress for an injected secret, the actual value in a file for a hostless one).
- It is a deeper change than a dispatcher tweak: it moves 0049's substitution from a confined-agent proxy to any tag-holding agent, which the implementation must carry (for example by routing those agents' egress through the substituting boundary). The gain is that every carve-out, confinement, file-vs-injected, relaunch, one-off, disappears.
- Protection follows the secret's type, not the agent's shape: a swappable (HTTPS) secret is still withheld as a placeholder and filled only at egress (0049), per-run and never stored (0037 point 3); a non-swappable secret is delivered as its actual value, which the agent necessarily holds (the W1 cost). The change is that the tag decides access uniformly, and the delivery is the best the secret's type allows, never a reason to withhold it.
- 0037's secret-forces-a-one-off is gone; the one-off is now purely the routing fallback of 0036 point 3 and 0107.
