// tagDiff is the change that takes a person's tags from before to after: the
// tags to add and the tags to remove, each in the order they are listed.
export function tagDiff(before: string[], after: string[]): { add: string[]; remove: string[] } {
  const was = new Set(before);
  const now = new Set(after);
  return {
    add: [...now].filter((t) => !was.has(t)),
    remove: [...was].filter((t) => !now.has(t)),
  };
}
