<script lang="ts">
  import { tagColour } from "../lib/tagcolor";
  import { openTag } from "../lib/tagview.svelte";

  // marks say the tag holds a deny or an ask rule, so a chip never hides that one exists
  let { name, deny = false, ask = false }: { name: string; deny?: boolean; ask?: boolean } = $props();
</script>

<button
  type="button"
  class={["inline-flex cursor-pointer items-center gap-1 rounded-full px-2.5 py-0.5 text-xs font-semibold text-white hover:brightness-110 focus-visible:outline-2 focus-visible:outline-offset-2", tagColour(name)]}
  title={"What " + name + " gives" + (deny ? ", with a deny rule" : "") + (ask ? ", with an ask rule" : "")}
  onclick={() => openTag(name)}
>
  {name}{#if deny}<span aria-label="has a deny rule">✕</span>{/if}{#if ask}<span aria-label="has an ask rule">?</span>{/if}
</button>
