import { defineConfig } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import tailwindcss from "@tailwindcss/vite";

// Two builds, both embedded in the binary (internal/webui): the admin UI in
// dist, served at /ui on the node's own listener, and the user UI (ADR-0162)
// in me-dist, served at /me on the user listener only. Keep the user build
// out of dist so the admin listener never serves it.
export default defineConfig(({ mode }) => ({
  root: mode === "me" ? "me" : ".",
  plugins: [tailwindcss(), svelte()],
  base: mode === "me" ? "/me/" : "/ui/",
  build: {
    outDir: mode === "me" ? "../../internal/webui/me-dist" : "../internal/webui/dist",
    emptyOutDir: true,
    // No inline scripts or styles: the page's content security policy allows
    // only files from pao itself.
    assetsInlineLimit: 0,
    modulePreload: { polyfill: false },
  },
  // During development, the API calls go to a running node: the user API on
  // ui.user_listen, the admin API on listen. ui.user_listen has no default;
  // 7745 is only an example, so change it to the address the node uses.
  server: mode === "me" ? { proxy: { "/me/api": "http://127.0.0.1:7745" } } : {
    proxy: { "/v1": "http://127.0.0.1:7744", "/ui/api": "http://127.0.0.1:7744" },
  },
}));
