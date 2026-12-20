import { doc } from "#lib/docs/index.ts";

export const prerender = true;

export function load() {
  return { doc: doc("th", "") };
}
