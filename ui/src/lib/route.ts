// route splits a page, the hash after "#/", into its path and its query, so
// "tasks/new?from=t-1" is the page tasks/new with from=t-1.
export function route(page: string): { path: string; params: URLSearchParams } {
  const i = page.indexOf("?");
  if (i < 0) return { path: page, params: new URLSearchParams() };
  return { path: page.slice(0, i), params: new URLSearchParams(page.slice(i + 1)) };
}

// triggerName suggests a trigger's name from a title: lowercase letters,
// digits, - and _, at most 64, as pao takes a trigger's name.
export function triggerName(title: string): string {
  const s = title
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/^[-_]+/, "")
    .replace(/-+$/, "")
    .slice(0, 64)
    .replace(/-+$/, "");
  return s;
}

// copyName is the name a duplicate of a trigger is offered under.
export function copyName(name: string): string {
  return (name.slice(0, 64 - "-copy".length) + "-copy").replace(/^[-_]+/, "");
}
