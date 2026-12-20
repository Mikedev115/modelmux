import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { dict, type Lang } from "#lib/i18n/index.ts";
import { docHref, DOC_KEYS, type DocSlug } from "#lib/route.ts";
import { DOCS, docFile } from "#lib/docs/manifest.ts";
import { renderMarkdown, type RenderedDoc } from "#lib/docs/markdown.ts";

export type { RenderedDoc };

// These loaders read from the repo root and are imported only from
// +page.server.ts and +server.ts, so node:fs never enters the client bundle.
export function doc(lang: Lang, slug: DocSlug): RenderedDoc {
  const source = readFileSync(resolve(process.cwd(), "..", docFile(lang, slug)), "utf8");
  return renderMarkdown(source, { lang, slug });
}

export type DocsIndexRow = {
  slug: DocSlug;
  href: string;
  label: string;
  description: string;
};

export function docsIndex(lang: Lang): DocsIndexRow[] {
  const t = dict(lang);
  return DOCS.map((entry) => {
    const page = t.docsUi.pages[DOC_KEYS[entry.slug]];
    return {
      slug: entry.slug,
      href: docHref(lang, entry.slug),
      label: page.label,
      description: page.description,
    };
  });
}
