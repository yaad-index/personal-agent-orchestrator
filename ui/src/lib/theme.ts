// The colour theme: the one the viewer chose here, or the system's. The choice
// is a convenience of this browser alone; when storage is unavailable the
// system's theme holds.

export type Theme = "pao-light" | "pao-dark";

const key = "pao-theme";

function stored(): Theme | null {
  try {
    const v = localStorage.getItem(key);
    return v === "pao-light" || v === "pao-dark" ? v : null;
  } catch {
    return null;
  }
}

function system(): Theme {
  return matchMedia("(prefers-color-scheme: dark)").matches ? "pao-dark" : "pao-light";
}

// current is the theme the page shows.
export function current(): Theme {
  return stored() ?? system();
}

// apply shows the theme the viewer chose, if any; otherwise daisyUI follows
// the system's.
export function apply(): void {
  const t = stored();
  if (t) document.documentElement.dataset.theme = t;
  else delete document.documentElement.dataset.theme;
}

// toggle switches to the other theme and remembers it here.
export function toggle(): Theme {
  const next: Theme = current() === "pao-dark" ? "pao-light" : "pao-dark";
  try {
    localStorage.setItem(key, next);
  } catch {
    // not remembered: it holds until the page is reloaded
  }
  document.documentElement.dataset.theme = next;
  return next;
}
