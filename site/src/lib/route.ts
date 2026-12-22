import { BASE_PATH } from "#lib/base.ts";
import { langPath, type Lang } from "#lib/i18n/index.ts";
import { langOf, stripBase } from "#lib/lang.ts";

export type Section = "landing" | "docs";
// URL slugs of the fixed documentation pages. "" is the docs index under
// /docs/; the others live at /docs/<slug>/.
export type DocSlug = "" | "install" | "cli" | "agents" | "security";
export type DocKey = "overview" | "install" | "cli" | "agents" | "security";

// Dictionary keys for the doc pages: the docs index is the overview.
export const DOC_KEYS: Record<DocSlug, DocKey> = {
  "": "overview",
  install: "install",
  cli: "cli",
  agents: "agents",
  security: "security",
};

export type Route = { lang: Lang; section: Section; slug?: DocSlug };

const DOC_PAGES: DocSlug[] = ["install", "cli", "agents", "security"];

// Fixed page table. Anything that is not one of these pages is not a route.
export function routeOf(pathname: string): Route | null {
  const lang = langOf(pathname);
  let rest = stripBase(pathname);
  if (rest === "/th") rest = "/";
  else if (rest.startsWith("/th/")) rest = rest.slice(3);
  const segments = rest.split("/").filter(Boolean);
  if (segments.length === 0) return { lang, section: "landing" };
  if (segments[0] === "docs") {
    if (segments.length === 1) return { lang, section: "docs", slug: "" };
    if (segments.length === 2 && (DOC_PAGES as string[]).includes(segments[1])) {
      return { lang, section: "docs", slug: segments[1] as DocSlug };
    }
  }
  return null;
}

export function homeHref(lang: Lang): string {
  return `${BASE_PATH}${langPath(lang)}`;
}

export function docHref(lang: Lang, slug: DocSlug = ""): string {
  return `${BASE_PATH}${langPath(lang)}docs/${slug === "" ? "" : `${slug}/`}`;
}

export function pageHref(lang: Lang, section: Section, slug: DocSlug = ""): string {
  return section === "docs" ? docHref(lang, slug) : homeHref(lang);
}

const SITE_ORIGIN = "https://mikedev115.github.io";

export function absoluteUrl(href: string): string {
  return `${SITE_ORIGIN}${href}`;
}
