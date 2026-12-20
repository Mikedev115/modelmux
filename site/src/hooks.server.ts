import type { Handle } from "@sveltejs/kit/hooks";
import { LANG_TAG } from "#lib/i18n/index.ts";
import { langOf } from "#lib/lang.ts";

// app.html carries %lang%; the prerendered file has to say en or th before any
// script runs, for crawlers, screen readers and the font fallback chain.
export const handle: Handle = ({ event, resolve }) =>
  resolve(event, {
    transformPageChunk: ({ html }) => html.replace("%lang%", LANG_TAG[langOf(event.url.pathname)]),
  });
