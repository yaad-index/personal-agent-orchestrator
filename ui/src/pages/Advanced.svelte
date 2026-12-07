<script lang="ts">
  import { advanced } from "../lib/nav";
</script>

<section>
  <h1 class="text-2xl font-bold">Advanced</h1>
  <p class="mt-1 max-w-2xl opacity-70">
    The pages below show pao's own records as they are stored. Everything you do day to day is on the pages above; these are for when you need the detail.
  </p>
  <ul class="mt-6 grid gap-3 sm:grid-cols-2">
    {#each advanced as item (item.href)}
      <li>
        <a href={item.href} class="d-card d-card-border block h-full bg-base-100 transition hover:border-primary hover:shadow-sm">
          <div class="d-card-body gap-1 p-4">
            <h2 class="d-card-title text-base">{item.label}</h2>
            <p class="text-sm opacity-70">{item.about}</p>
          </div>
        </a>
      </li>
    {/each}
  </ul>
</section>
