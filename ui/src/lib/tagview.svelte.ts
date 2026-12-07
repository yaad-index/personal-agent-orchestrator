// The one tag dialog the whole UI shares: a chip anywhere opens it on its tag.
export const tagView = $state({ name: "" });

export function openTag(name: string) {
  tagView.name = name;
}

export function closeTag() {
  tagView.name = "";
}
