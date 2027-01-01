import { defineConfig } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import tailwindcss from "@tailwindcss/vite";

// Only the admin build is embedded and served. Keep the user build
// outside dist so it cannot be reached through the admin listener.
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
  // ui.user_listen, the admin API on listen.
  server: mode === "me" ? { proxy: { "/me/api": "http://127.0.0.1:7745" } } : {
    proxy: { "/v1": "http://127.0.0.1:7744", "/ui/api": "http://127.0.0.1:7744" },
  },
}));
