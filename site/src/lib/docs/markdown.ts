import { Marked, type RendererObject, type Token, type Tokens } from "marked";
import type { Lang } from "#lib/i18n/index.ts";
import { docFile, docFromFile } from "#lib/docs/manifest.ts";
import { docHref, type DocSlug } from "#lib/route.ts";

export type TocEntry = { id: string; text: string; level: number };
export type RenderedDoc = { title: string; html: string; toc: TocEntry[]; source: string };

export type RenderContext = { lang: Lang; slug: DocSlug };

const GITHUB_BLOB = "https://github.com/Mikedev115/modelmux/blob/main/";

// Same algorithm as the reference site: lowercase, drop Markdown punctuation,
// then any run that is not a letter, mark or digit becomes one dash. \p{M}
// keeps Thai vowel and tone marks inside the word instead of splitting it.
export function anchor(text: string): string {
  return text
    .toLowerCase()
    .replace(/[`*_[\]()]/g, "")
    .replace(/[^\p{L}\p{M}\p{N}]+/gu, "-")
    .replace(/^-+|-+$/g, "");
}

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function inlineText(tokens: Token[] | undefined, fallback = ""): string {
  if (!tokens || tokens.length === 0) return fallback;
  return tokens
    .map((token) => {
      if ("tokens" in token && Array.isArray(token.tokens) && token.tokens.length > 0) {
        const text = "text" in token && typeof token.text === "string" ? token.text : "";
        return inlineText(token.tokens, text);
      }
      if ("text" in token && typeof token.text === "string") return token.text;
      if (token.type === "br") return " ";
      return "";
    })
    .join("");
}

function splitTarget(href: string): { path: string; query: string; hash: string } {
  let rest = href;
  let hash = "";
  const hashAt = rest.indexOf("#");
  if (hashAt >= 0) {
    hash = rest.slice(hashAt);
    rest = rest.slice(0, hashAt);
  }
  let query = "";
  const queryAt = rest.indexOf("?");
  if (queryAt >= 0) {
    query = rest.slice(queryAt);
    rest = rest.slice(0, queryAt);
  }
  return { path: rest, query, hash };
}

function normalizeRepoPath(baseFile: string, target: string): string {
  const parts = target.startsWith("/") ? [] : baseFile.split("/").slice(0, -1);
  for (const segment of target.split("/")) {
    if (segment === "" || segment === ".") continue;
    if (segment === "..") {
      parts.pop();
      continue;
    }
    parts.push(segment);
  }
  return parts.join("/");
}

function rewriteHref(href: string, ctx: RenderContext): { href: string; external: boolean } {
  if (href.startsWith("#")) return { href, external: false };
  if (/^https?:\/\//i.test(href)) return { href, external: true };
  if (/^[a-z][a-z0-9+.-]*:/i.test(href)) return { href, external: false };

  const { path, query, hash } = splitTarget(href);
  if (path === "") return { href, external: false };

  const repoPath = normalizeRepoPath(docFile(ctx.lang, ctx.slug), path);
  if (repoPath.endsWith(".md")) {
    const target = docFromFile(repoPath);
    if (target) return { href: `${docHref(target.lang, target.slug)}${hash}`, external: false };
  }
  return { href: `${GITHUB_BLOB}${repoPath}${query}${hash}`, external: true };
}

// No sanitizer: every page renders Markdown committed in this repository, never
// user input, so the generated HTML (including raw HTML allowed by GFM) is trusted.
export function renderMarkdown(md: string, ctx: RenderContext): RenderedDoc {
  const lexer = new Marked({ gfm: true });
  const tokens = lexer.lexer(md);

  const ids = new WeakMap<Token, string>();
  const used = new Set<string>();
  const toc: TocEntry[] = [];
  let title = "";
  let sawH1 = false;

  lexer.walkTokens(tokens, (token) => {
    if (token.type !== "heading") return;
    const heading = token as Tokens.Heading;
    const text = inlineText(heading.tokens, heading.text).trim();
    const base = anchor(text) || "section";
    let id = base;
    let n = 1;
    while (used.has(id)) {
      n += 1;
      id = `${base}-${n}`;
    }
    used.add(id);
    ids.set(token, id);
    if (heading.depth === 1 && !sawH1) {
      title = text;
      sawH1 = true;
    }
    if (heading.depth === 2 || heading.depth === 3) {
      toc.push({ id, text, level: heading.depth });
    }
  });

  const renderer: RendererObject = {
    heading(token: Tokens.Heading) {
      const body = this.parser.parseInline(token.tokens);
      const id = ids.get(token);
      const attr = id ? ` id="${escapeHtml(id)}"` : "";
      return `<h${token.depth}${attr}>${body}</h${token.depth}>\n`;
    },
    code(token: Tokens.Code) {
      const lang = (token.lang ?? "").trim().split(/\s+/)[0] ?? "";
      const body = token.escaped ? token.text : escapeHtml(token.text);
      const cls = lang ? ` class="language-${escapeHtml(lang)}"` : "";
      return `<pre data-lang="${escapeHtml(lang)}"><code${cls}>${body}</code></pre>\n`;
    },
    link(token: Tokens.Link) {
      const body = this.parser.parseInline(token.tokens);
      const target = rewriteHref(token.href, ctx);
      const attrs = [`href="${escapeHtml(target.href)}"`];
      if (token.title) attrs.push(`title="${escapeHtml(token.title)}"`);
      if (target.external) attrs.push('target="_blank"', 'rel="noopener"');
      return `<a ${attrs.join(" ")}>${body}</a>`;
    },
  };

  const parser = new Marked({ gfm: true, renderer });
  let html = parser.parser(tokens);
  html = html.replace(/<table>[\s\S]*?<\/table>/g, (table) => `<div class="table-scroll" tabindex="0">${table}</div>`);

  return { title: title || toc[0]?.text || "modelmux docs", html, toc, source: md };
}
