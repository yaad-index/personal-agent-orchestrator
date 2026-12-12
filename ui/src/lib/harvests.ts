// How the Harvests page orders the store: by recipe, and within a recipe as a
// tree of what each harvest was made on top of.

import type { Harvest } from "./api";

// Node is a harvest in the tree, with the harvests made on top of it.
export interface Node {
  h: Harvest;
  depth: number;
  // parentGone says it names a seed the list does not hold: deleted, or of
  // another recipe
  parentGone: boolean;
}

// RecipeGroup is the harvests of agents spawned from one recipe, as a tree
// flattened in reading order.
export interface RecipeGroup {
  recipe: string;
  rows: Node[];
  bytes: number;
}

const newestFirst = (a: Harvest, b: Harvest) => b.time.localeCompare(a.time) || a.id.localeCompare(b.id);

// byRecipe groups the harvests by recipe, the harvests of no known recipe
// last, and orders each group as a tree: a harvest under the one it was made
// on top of, newest first at each level. With flat, each group is a plain
// list, newest first.
export function byRecipe(list: Harvest[], flat = false): RecipeGroup[] {
  const groups = new Map<string, Harvest[]>();
  for (const h of list) {
    const r = h.recipe ?? "";
    groups.set(r, [...(groups.get(r) ?? []), h]);
  }
  const out: RecipeGroup[] = [];
  for (const [recipe, hs] of groups) {
    const ids = new Set(hs.map((h) => h.id));
    const children = new Map<string, Harvest[]>();
    const roots: Harvest[] = [];
    for (const h of hs) {
      if (!flat && h.seed && ids.has(h.seed) && h.seed !== h.id) children.set(h.seed, [...(children.get(h.seed) ?? []), h]);
      else roots.push(h);
    }
    const rows: Node[] = [];
    const seen = new Set<string>();
    const walk = (h: Harvest, depth: number) => {
      if (seen.has(h.id)) return;
      seen.add(h.id);
      rows.push({ h, depth, parentGone: !!h.seed && (flat ? false : !ids.has(h.seed)) });
      for (const c of (children.get(h.id) ?? []).sort(newestFirst)) walk(c, depth + 1);
    };
    for (const h of roots.sort(newestFirst)) walk(h, 0);
    // a cycle no seed can make leaves a harvest unreached; it is listed all the same
    for (const h of hs.sort(newestFirst)) walk(h, 0);
    out.push({ recipe, rows, bytes: hs.reduce((n, h) => n + h.bytes, 0) });
  }
  return out.sort((a, b) => Number(!a.recipe) - Number(!b.recipe) || a.recipe.localeCompare(b.recipe));
}

// curated reports whether the operator added or deleted a file since the run.
export const curated = (h: Harvest) => (h.changes ?? []).some((c) => c.op !== "label");

// origin says what a harvest's working directory was made from, in words.
export function origin(h: Harvest): string {
  if (h.seed) return "made on top of " + h.seed;
  if (h.fresh) return "made fresh";
  return "seed not recorded";
}

// name is how a harvest reads: the operator's label, or its agent.
export const name = (h: Harvest) => h.label || h.agent;
