import { existsSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { anchor, renderMarkdown } from "#lib/docs/markdown.ts";
import { DOCS, SLUGS, docFile } from "#lib/docs/manifest.ts";
import { absoluteUrl, docHref, DOC_KEYS } from "#lib/route.ts";
import { VERSION } from "#lib/version.ts";
import { dict, LANGS, type Lang } from "#lib/i18n/index.ts";

const REPO = resolve(process.cwd(), "..");
const BUILD = resolve(process.cwd(), "build");

function buildFile(rel: string): string {
  if (!existsSync(BUILD)) {
    throw new Error("site/build/ is missing — run `pnpm build` first (gate order: pnpm check && pnpm build && pnpm test)");
  }
  const file = resolve(BUILD, rel);
  if (!existsSync(file)) {
    throw new Error(`built file missing: ${rel} — run pnpm build (gate order: pnpm check && pnpm build && pnpm test)`);
  }
  return readFileSync(file, "utf8");
}

function rendered(lang: Lang, slug: (typeof SLUGS)[number]) {
  const source = readFileSync(resolve(REPO, docFile(lang, slug)), "utf8");
  return { source, doc: renderMarkdown(source, { lang, slug }) };
}

const ALLOWED_INTERNAL = new Set([
  "/modelmux/",
  "/modelmux/th/",
  ...LANGS.flatMap((lang) => SLUGS.map((slug) => docHref(lang, slug))),
]);

describe("renderMarkdown on the docs sources", () => {
  it("has exactly one H1 per page", () => {
    for (const lang of LANGS) {
      for (const slug of SLUGS) {
        const { doc } = rendered(lang, slug);
        const count = (doc.html.match(/<h1[\s>]/g) ?? []).length;
        expect(count, `${docFile(lang, slug)}: H1 count`).toBe(1);
      }
    }
  });

  it("gives every toc entry a unique non-empty id that exists in the HTML", () => {
    for (const lang of LANGS) {
      for (const slug of SLUGS) {
        const { doc } = rendered(lang, slug);
        const file = docFile(lang, slug);
        const ids = doc.toc.map((entry) => entry.id);
        expect(ids.length, `${file}: toc should not be empty`).toBeGreaterThan(0);
        expect(new Set(ids).size, `${file}: duplicate toc ids`).toBe(ids.length);
        for (const entry of doc.toc) {
          expect(entry.id.length, `${file}: empty toc id`).toBeGreaterThan(0);
          expect(doc.html.includes(`id="${entry.id}"`), `${file}: missing id="${entry.id}" in HTML`).toBe(true);
        }
      }
    }
  });

  it("keeps no .md hrefs except to the repository on GitHub", () => {
    for (const lang of LANGS) {
      for (const slug of SLUGS) {
        const { doc } = rendered(lang, slug);
        const hrefs = [...doc.html.matchAll(/href="([^"]*)"/g)].map((m) => m[1]);
        const md = hrefs.filter(
          (href) =>
            href.split("#")[0].endsWith(".md") &&
            !href.startsWith("https://github.com/Mikedev115/modelmux/blob/main/"),
        );
        expect(md, `${docFile(lang, slug)}: .md hrefs left in output`).toEqual([]);
      }
    }
  });

  it("points every internal /modelmux/ href at a page that exists", () => {
    for (const lang of LANGS) {
      for (const slug of SLUGS) {
        const { doc } = rendered(lang, slug);
        const unknown = [...doc.html.matchAll(/href="([^"]*)"/g)]
          .map((m) => m[1])
          .filter((href) => href.startsWith("/modelmux/"))
          .map((href) => href.split("#")[0])
          .filter((href) => !ALLOWED_INTERNAL.has(href));
        expect(unknown, `${docFile(lang, slug)}: internal hrefs outside the route table`).toEqual([]);
      }
    }
  });

  it("wraps every table in .table-scroll and emits no unwrapped table", () => {
    for (const lang of LANGS) {
      for (const slug of SLUGS) {
        const { doc } = rendered(lang, slug);
        const file = docFile(lang, slug);
        const tables = (doc.html.match(/<table>/g) ?? []).length;
        const wrapped = (doc.html.match(/<div class="table-scroll" tabindex="0"><table>/g) ?? []).length;
        expect(wrapped, `${file}: wrapped table count`).toBe(tables);
        if (tables > 0) expect(doc.html.includes('class="table-scroll"'), `${file}: missing .table-scroll`).toBe(true);
      }
    }
  });

  it("turns fenced code blocks into pre[data-lang] with a language class", () => {
    for (const lang of LANGS) {
      for (const slug of SLUGS) {
        const { doc } = rendered(lang, slug);
        const file = docFile(lang, slug);
        const pres = (doc.html.match(/<pre data-lang="[^"]*">/g) ?? []).length;
        const closes = (doc.html.match(/<\/pre>/g) ?? []).length;
        expect(pres, `${file}: pre blocks`).toBeGreaterThan(0);
        expect(pres, `${file}: unclosed pre count`).toBe(closes);
        expect(doc.html, `${file}: raw fence left in HTML`).not.toContain("```");
      }
    }
  });

  it("anchors Thai text without splitting vowel and tone marks", () => {
    expect(anchor("Hello, World!")).toBe("hello-world");
    expect(anchor("การตั้งค่า (`hub.json`)")).toBe("การตั้งค่า-hub-json");
    expect(anchor("ทำอะไร")).toBe("ทำอะไร");
  });

  it("dedupes repeated heading anchors with -2, -3", () => {
    const doc = renderMarkdown("## Same\n\n### Same\n\n## Same\n", { lang: "en", slug: "" });
    expect(doc.toc.map((entry) => [entry.id, entry.level])).toEqual([
      ["same", 2],
      ["same-2", 3],
      ["same-3", 2],
    ]);
    expect(doc.html).toContain('id="same"');
    expect(doc.html).toContain('id="same-2"');
    expect(doc.html).toContain('id="same-3"');
  });

  it("rewrites manifest links, repo files, external URLs and pure anchors", () => {
    const md = [
      "[cli](docs/cli.md)",
      "[cli th](docs/cli.th.md)",
      "[agents](docs/agents.md#golden-path)",
      "[security](SECURITY.md)",
      "[cfg](hub.example.json#backends)",
      "[ext](https://example.com/x)",
      "[jump](#here)",
    ].join("\n\n");
    const doc = renderMarkdown(md, { lang: "en", slug: "" });
    expect(doc.html).toContain('<a href="/modelmux/docs/cli/">cli</a>');
    expect(doc.html).toContain('<a href="/modelmux/th/docs/cli/">cli th</a>');
    expect(doc.html).toContain('<a href="/modelmux/docs/agents/#golden-path">agents</a>');
    expect(doc.html).toContain('<a href="/modelmux/docs/security/">security</a>');
    expect(doc.html).toContain(
      '<a href="https://github.com/Mikedev115/modelmux/blob/main/hub.example.json#backends" target="_blank" rel="noopener">cfg</a>',
    );
    expect(doc.html).toContain(
      '<a href="https://example.com/x" target="_blank" rel="noopener">ext</a>',
    );
    expect(doc.html).toContain('<a href="#here">jump</a>');
    expect(doc.html).not.toMatch(/href="[^"]*\.md"/);
  });

  it("resolves relative links from a docs subpage and escapes code block HTML", () => {
    const md = "[agents](agents.md)\n\n```json\n{\"a\":\"<b>\"}\n```\n";
    const doc = renderMarkdown(md, { lang: "en", slug: "cli" });
    expect(doc.html).toContain('<a href="/modelmux/docs/agents/">agents</a>');
    expect(doc.html).toContain('<pre data-lang="json"><code class="language-json">');
    expect(doc.html).toContain("&lt;b&gt;");
  });
});

describe("docs routes and metadata", () => {
  it("docHref produces the docs paths in both languages", () => {
    expect(SLUGS).toEqual(["", "install", "cli", "agents", "security"]);
    expect(SLUGS.map((slug) => docHref("en", slug))).toEqual([
      "/modelmux/docs/",
      "/modelmux/docs/install/",
      "/modelmux/docs/cli/",
      "/modelmux/docs/agents/",
      "/modelmux/docs/security/",
    ]);
    expect(SLUGS.map((slug) => docHref("th", slug))).toEqual([
      "/modelmux/th/docs/",
      "/modelmux/th/docs/install/",
      "/modelmux/th/docs/cli/",
      "/modelmux/th/docs/agents/",
      "/modelmux/th/docs/security/",
    ]);
  });

  it("reads the hub version from internal/cli/cli.go", () => {
    const cli = readFileSync(resolve(REPO, "internal/cli/cli.go"), "utf8");
    expect(VERSION).toMatch(/^\d+\.\d+\.\d+$/);
    expect(cli).toContain(`const Version = "${VERSION}"`);
  });

  it("ships a static 404 page linking both home pages", () => {
    const html = readFileSync(resolve(process.cwd(), "static/404.html"), "utf8");
    expect(html).toContain('href="/modelmux/"');
    expect(html).toContain('href="/modelmux/th/"');
  });
});

describe("built docs output", () => {
  const docsFiles = LANGS.flatMap((lang) =>
    SLUGS.map((slug) => {
      const dir = slug === "" ? "" : `${slug}/`;
      const rel = lang === "th" ? `th/docs/${dir}index.html` : `docs/${dir}index.html`;
      return { lang, slug, rel };
    }),
  );

  it("has all docs HTML files and llms.txt after build", () => {
    for (const { rel } of docsFiles) {
      expect(() => buildFile(rel), `missing built page ${rel}`).not.toThrow();
    }
    const llms = buildFile("llms.txt");
    expect(llms.startsWith("# modelmux docs")).toBe(true);
    const urls = [...llms.matchAll(/https:\/\/mikedev115\.github\.io\/modelmux\/[^\s)]+/g)].map((m) => m[0]);
    const expected = LANGS.flatMap((lang) => SLUGS.map((slug) => absoluteUrl(docHref(lang, slug))));
    expect(urls.length, "llms.txt should list every docs page once").toBe(expected.length);
    expect(new Set(urls).size, "llms.txt URLs should be unique").toBe(expected.length);
    expect([...urls].sort()).toEqual([...expected].sort());
  });

  it("emits per-page title, description, canonical and alternates for all docs pages", () => {
    for (const { lang, slug, rel } of docsFiles) {
      const html = buildFile(rel);
      const t = dict(lang);
      const meta = t.meta.docs[DOC_KEYS[slug]];
      const title = /<title>([^<]*)<\/title>/.exec(html)?.[1];
      expect(title, `${rel}: title`).toBe(meta.title);
      const description = /<meta name="description" content="([^"]*)"/.exec(html)?.[1];
      expect(description, `${rel}: description`).toBe(meta.description);
      const canonical = absoluteUrl(docHref(lang, slug));
      expect(/<link rel="canonical" href="([^"]*)"/.exec(html)?.[1], `${rel}: canonical`).toBe(canonical);
      const alternates = [...html.matchAll(/<link rel="alternate" hreflang="([^"]+)" href="([^"]*)"/g)].map((m) => [
        m[1],
        m[2],
      ]);
      expect(alternates, `${rel}: alternates`).toEqual([
        ["en", absoluteUrl(docHref("en", slug))],
        ["th", absoluteUrl(docHref("th", slug))],
        ["x-default", absoluteUrl(docHref("en", slug))],
      ]);
    }
  });

  it("documents the manifest pages in each language in llms.txt labels", () => {
    const llms = buildFile("llms.txt");
    for (const lang of LANGS) {
      const t = dict(lang);
      for (const entry of DOCS) {
        const page = t.docsUi.pages[entry.key];
        expect(llms, `llms.txt missing ${lang} label ${page.label}`).toContain(`[${page.label}]`);
        expect(llms, `llms.txt missing ${lang} description`).toContain(page.description);
      }
    }
  });
});
