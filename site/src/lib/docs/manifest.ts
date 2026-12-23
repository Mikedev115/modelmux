import type { Lang } from "#lib/i18n/index.ts";
import type { DocKey, DocSlug } from "#lib/route.ts";

// The one table of documentation pages: URL slug, repo source in each
// language, sidebar group and the dictionary key that names the page.
export type DocGroup = "start" | "ref";

export type DocEntry = {
  slug: DocSlug;
  key: DocKey;
  group: DocGroup;
  en: string;
  th: string;
};

export const DOCS: readonly DocEntry[] = [
  { slug: "", key: "overview", group: "start", en: "README.md", th: "README.th.md" },
  { slug: "install", key: "install", group: "start", en: "docs/install.md", th: "docs/install.th.md" },
  { slug: "cli", key: "cli", group: "start", en: "docs/cli.md", th: "docs/cli.th.md" },
  { slug: "agents", key: "agents", group: "ref", en: "docs/agents.md", th: "docs/agents.th.md" },
  { slug: "security", key: "security", group: "ref", en: "SECURITY.md", th: "SECURITY.th.md" },
];

export const SLUGS: DocSlug[] = DOCS.map((entry) => entry.slug);

export const GROUPS: { id: DocGroup; labelKey: "groupStart" | "groupOperate" }[] = [
  { id: "start", labelKey: "groupStart" },
  { id: "ref", labelKey: "groupOperate" },
];

export function docEntry(slug: DocSlug): DocEntry | undefined {
  return DOCS.find((entry) => entry.slug === slug);
}

export function isDocSlug(value: string): value is DocSlug {
  return DOCS.some((entry) => entry.slug === value);
}

export function docFile(lang: Lang, slug: DocSlug): string {
  const entry = docEntry(slug);
  if (!entry) throw new Error(`unknown docs slug: ${slug}`);
  return lang === "th" ? entry.th : entry.en;
}

// Reverse lookup for rewriting links between the markdown sources.
export function docFromFile(file: string): { lang: Lang; slug: DocSlug } | null {
  for (const entry of DOCS) {
    if (entry.en === file) return { lang: "en", slug: entry.slug };
    if (entry.th === file) return { lang: "th", slug: entry.slug };
  }
  return null;
}
