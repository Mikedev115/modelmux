import { error } from "@sveltejs/kit";
import { dict } from "#lib/i18n/index.ts";
import { doc } from "#lib/docs/index.ts";
import { SLUGS, isDocSlug } from "#lib/docs/manifest.ts";
import type { EntryGenerator, PageServerLoad } from "./$types";

export const prerender = true;

export const entries: EntryGenerator = () =>
  SLUGS.filter((slug) => slug !== "").map((slug) => ({ slug }));

export const load: PageServerLoad = ({ params }) => {
  if (!isDocSlug(params.slug) || params.slug === "") {
    error(404, dict("th").docsUi.notFound);
  }
  return { slug: params.slug, doc: doc("th", params.slug) };
};
