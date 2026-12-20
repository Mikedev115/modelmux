import { sveltekit } from '@sveltejs/kit/vite';
import adapter from '@sveltejs/adapter-static';
import { defineConfig } from 'vite';

// The site is published from GitHub Pages under /modelmux, so every internal
// URL and asset carries that prefix. This is the one place that decides it;
// src/lib/base.ts reads the same value back through __BASE_PATH__.
const base = '/modelmux';

export default defineConfig({
  define: { __BASE_PATH__: JSON.stringify(base) },
  plugins: [
    sveltekit({
      adapter: adapter({ pages: 'build', assets: 'build', fallback: undefined, precompress: false, strict: true }),
      // relative: false keeps every emitted asset URL under /modelmux/... (the
      // SvelteKit default makes them ./_app/... relative to the page).
      paths: { base, relative: false },
      // trailingSlash lives in src/routes/+layout.ts in SvelteKit 3 (the plugin
      // rejects it as a config key). Every route is prerendered now, so a link
      // to something that was not built fails the build instead of warning.
      prerender: { handleHttpError: 'fail' }
    })
  ]
});
