import type { Bundle, Fence } from "./api";
import { action, denyText } from "./capabilities";

// TagRules are the deny and ask rules on what a tag gives: its own, and the
// node's on its tools, with the commands its exec block refuses.
export interface TagRules {
  fences: Fence[];
  refused: string[];
  deny: boolean;
  ask: boolean;
}

export function tagRules(b: Bundle | undefined, name: string, fences: Fence[]): TagRules {
  const tools = new Set((b?.tools ?? []).map(action));
  if (b?.exec) tools.add(action("exec"));
  // every rule on a tool it gives, wherever the rule is set, and the tag's own
  const mine = fences.filter((f) => tools.has(f.tool) || (f.source === "tag" && f.tag === name));
  const refused = (b?.exec?.deny ?? []).map(denyText);
  return {
    fences: mine,
    refused,
    deny: refused.length > 0 || mine.some((f) => f.effect === "deny"),
    ask: mine.some((f) => f.effect === "ask"),
  };
}
