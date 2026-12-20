import { defineConfig } from "vitest/config";

// The tests read the dictionaries and routing helpers directly, with no
// SvelteKit plugin in the way. base.ts needs the compile-time define the real
// build supplies through vite.config.ts.
export default defineConfig({
  define: { __BASE_PATH__: JSON.stringify("/modelmux") },
  test: { include: ["test/**/*.test.ts"] },
});
