// A tag's colour: the same tag is the same colour everywhere. Solid colours
// with white text read on both themes. The classes are written out whole so
// the stylesheet build keeps them.
const palette = [
  "bg-sky-700",
  "bg-emerald-700",
  "bg-violet-600",
  "bg-rose-600",
  "bg-teal-700",
  "bg-indigo-600",
  "bg-fuchsia-700",
  "bg-orange-700",
  "bg-cyan-700",
  "bg-pink-700",
  "bg-blue-600",
  "bg-green-700",
];

// tagColour picks the tag's colour by a hash of its name (FNV-1a).
export function tagColour(name: string): string {
  let h = 0x811c9dc5;
  for (let i = 0; i < name.length; i++) {
    h ^= name.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return palette[(h >>> 0) % palette.length];
}
