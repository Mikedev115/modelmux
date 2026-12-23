import { existsSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { dict, type Lang } from "#lib/i18n/index.ts";
import { DOC_KEYS, docHref, type DocSlug } from "#lib/route.ts";
import { SLUGS } from "#lib/docs/manifest.ts";

const BUILD = resolve(process.cwd(), "build");

function built(rel: string): string {
  if (!existsSync(BUILD)) {
    throw new Error("site/build/ is missing — run `pnpm build` before `pnpm test` (gate order: pnpm check && pnpm build && pnpm test)");
  }
  const file = resolve(BUILD, rel);
  if (!existsSync(file)) {
    throw new Error(`built page missing: ${rel} — run pnpm build (gate order: pnpm check && pnpm build && pnpm test)`);
  }
  return readFileSync(file, "utf8");
}

function attrs(tag: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const match of tag.matchAll(/([a-zA-Z-]+)="([^"]*)"/g)) out[match[1]] = match[2];
  return out;
}

function anchors(html: string): { href: string; text: string; attrs: Record<string, string> }[] {
  return [...html.matchAll(/<a\b([^>]*)>([\s\S]*?)<\/a>/g)].map((match) => ({
    href: attrs(match[1]).href ?? "",
    text: match[2].replace(/<[^>]*>/g, "").trim(),
    attrs: attrs(match[1]),
  }));
}

function headerOf(html: string): string {
  const match = /<header[\s\S]*?<\/header>/.exec(html);
  if (!match) throw new Error("built page has no <header>");
  return match[0];
}

function navOf(html: string, className: string): string {
  const match = new RegExp(`<nav class="${className}"[^>]*>([\\s\\S]*?)</nav>`).exec(html);
  if (!match) throw new Error(`missing <nav class="${className}">`);
  return match[0];
}

function controlsOf(header: string): string {
  const match = /<div class="site-controls">([\s\S]*?)<\/div>/.exec(header);
  if (!match) throw new Error("missing .site-controls");
  return match[0];
}

function controlsChecks(header: string, lang: Lang, docsSlug: DocSlug | null) {
  const controls = controlsOf(header);
  const other: Lang = lang === "th" ? "en" : "th";
  const expectedOther = docsSlug === null ? (other === "th" ? "/modelmux/th/" : "/modelmux/") : docHref(other, docsSlug);
  const links = anchors(controls);
  expect(links.length, `${lang}: controls links`).toBe(2);
  const github = links.find((a) => a.href === "https://github.com/Mikedev115/modelmux");
  expect(github, `${lang}: GitHub control`).toBeTruthy();
  expect(github!.attrs.target).toBe("_blank");
  expect(github!.attrs.rel).toBe("noopener");
  const langSwitch = links.find((a) => (a.attrs.class ?? "").includes("lang-switch"));
  expect(langSwitch, `${lang}: language switch`).toBeTruthy();
  expect(langSwitch!.href).toBe(expectedOther);
  expect(langSwitch!.attrs.hreflang).toBe(other);
  expect(controls.match(/<button\b/g) ?? [], `${lang}: theme button count`).toHaveLength(1);
  expect(controls).toContain('class="pill theme-toggle"');
}

describe("landing header", () => {
  it("has Features, Install, Quickstart and Docs in English plus GitHub, TH switch and theme button", () => {
    const header = headerOf(built("index.html"));
    const t = dict("en");
    const nav = anchors(navOf(header, "site-nav"));
    expect(nav.map((a) => [a.href, a.text])).toEqual([
      ["#features", t.nav.features],
      ["#install", t.nav.install],
      ["#quickstart", t.nav.quickstart],
      ["/modelmux/docs/", t.nav.docs],
    ]);
    controlsChecks(header, "en", null);
  });

  it("has the same four links in Thai plus the EN switch and theme button", () => {
    const header = headerOf(built("th/index.html"));
    const t = dict("th");
    const nav = anchors(navOf(header, "site-nav"));
    expect(nav.map((a) => [a.href, a.text])).toEqual([
      ["#features", t.nav.features],
      ["#install", t.nav.install],
      ["#quickstart", t.nav.quickstart],
      ["/modelmux/th/docs/", t.nav.docs],
    ]);
    controlsChecks(header, "th", null);
  });
});

describe("docs headers", () => {
  const pages = (["en", "th"] as const).flatMap((lang) =>
    SLUGS.map((slug) => {
      const dir = slug === "" ? "" : `${slug}/`;
      const rel = lang === "th" ? `th/docs/${dir}index.html` : `docs/${dir}index.html`;
      return { lang, slug, rel };
    }),
  );

  it("has only the single Docs link in the primary nav, with no doc subpages or landing anchors", () => {
    for (const { lang, slug, rel } of pages) {
      const header = headerOf(built(rel));
      const t = dict(lang);
      const nav = anchors(navOf(header, "site-nav"));
      expect(nav.length, `${rel}: primary nav link count`).toBe(1);
      expect(nav[0].href, `${rel}: primary nav href`).toBe(docHref(lang, ""));
      expect(nav[0].text, `${rel}: primary nav label`).toBe(t.nav.docs);
      expect(nav[0].attrs["aria-current"], `${rel}: primary nav current`).toBe(slug === "" ? "page" : undefined);
      // The language switch necessarily points at the same page in the other
      // language (nav.test.ts pins that); every other header link must stay
      // off the doc subpages and off the landing anchors.
      const headerLinks = anchors(header);
      const nonSwitch = headerLinks.filter((a) => !(a.attrs.class ?? "").includes("lang-switch"));
      expect(
        nonSwitch.map((a) => a.href).filter((href) => /\/docs\/(install|cli|agents|security)\//.test(href)),
        `${rel}: header links to a doc subpage`,
      ).toEqual([]);
      const otherSubpage = headerLinks
        .map((a) => a.href)
        .filter((href) => /\/docs\/(install|cli|agents|security)\//.test(href));
      expect(otherSubpage, `${rel}: only language switch may point at a doc subpage`).toEqual(
        slug === "" ? [] : [docHref(lang === "th" ? "en" : "th", slug)],
      );
      expect(header, `${rel}: header has landing anchor`).not.toMatch(/#(features|install|quickstart)/);
      expect([...header.matchAll(/aria-current="page"/g)].length, `${rel}: aria-current count in header`).toBe(
        slug === "" ? 1 : 0,
      );
      controlsChecks(header, lang, slug);
    }
  });
});

describe("docs sidebar", () => {
  const pages = (["en", "th"] as const).flatMap((lang) =>
    SLUGS.map((slug) => {
      const dir = slug === "" ? "" : `${slug}/`;
      const rel = lang === "th" ? `th/docs/${dir}index.html` : `docs/${dir}index.html`;
      return { lang, slug, rel };
    }),
  );

  it("has <nav aria-label=\"Docs\"> with the doc links of that language and the current one marked", () => {
    for (const { lang, slug, rel } of pages) {
      const html = built(rel);
      const match = /<nav\b[^>]*aria-label="Docs"[^>]*>([\s\S]*?)<\/nav>/.exec(html);
      expect(match, `${rel}: missing <nav aria-label="Docs">`).toBeTruthy();
      const links = anchors(match![1]);
      expect(links.map((a) => a.href), `${rel}: sidebar links order`).toEqual(SLUGS.map((s) => docHref(lang, s)));
      expect(links.length, `${rel}: sidebar link count`).toBe(SLUGS.length);
      const t = dict(lang);
      expect(links.map((a) => a.text), `${rel}: sidebar labels`).toEqual(
        SLUGS.map((s) => t.docsUi.pages[DOC_KEYS[s]].label),
      );
      const current = links.filter((a) => a.attrs["aria-current"] === "page");
      expect(current.length, `${rel}: current sidebar link count`).toBe(1);
      expect(current[0].href, `${rel}: current sidebar link`).toBe(docHref(lang, slug));
    }
  });
});
