// A field a form still lacks: its name as the form asks for it, and the id of
// the element to take the operator to.
export interface Lack {
  name: string;
  id: string;
}

// lacking keeps the fields whose check is true, in the order the form asks.
export function lacking(checks: [boolean, Lack][]): Lack[] {
  return checks.filter(([lacks]) => lacks).map(([, l]) => l);
}

// stillNeeded says what a form lacks before it can be sent; "" when nothing.
export function stillNeeded(lacks: Lack[]): string {
  const names = lacks.map((l) => l.name);
  if (names.length === 0) return "";
  const last = names.pop();
  return `Still needed: ${names.length ? `${names.join(", ")} and ${last}` : last}.`;
}

// showFirst takes the operator to the first field a form lacks.
export function showFirst(lacks: Lack[]) {
  const el = lacks.length ? document.getElementById(lacks[0].id) : null;
  if (!el) return;
  el.scrollIntoView({ block: "center" });
  const target = el instanceof HTMLFieldSetElement ? el.querySelector<HTMLElement>("input") : el;
  target?.focus({ preventScroll: true });
}
