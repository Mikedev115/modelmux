import { existsSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

// The site copies its palette and fonts from the hub stylesheet. The hub is the
// source of truth: values below are the hub's :root blocks (app.css:73-156 at
// copy time; the hub now keeps the same blocks in internal/server/ui/styles/
// tokens.css after its layered split). Restating them here catches an accidental
// edit on the site side; the hub files are read too for the parts shared verbatim
// (font files, unicode ranges, font stacks and easings).
const SITE = [
  ["--bg", "#0b0b0d"],
  ["--dot", "rgba(255, 255, 255, 0.065)"],
  ["--surface", "#141417"],
  ["--surface-hover", "#19191d"],
  ["--well", "#0d0d10"],
  ["--control", "#1e1e23"],
  ["--control-hover", "#28282f"],
  ["--control-active", "#31313a"],
  ["--ink", "#f4f4f5"],
  ["--ink-2", "#a1a1aa"],
  ["--dim", "#71717a"],
  ["--line", "#232329"],
  ["--line-strong", "#34343e"],
  ["--line-dash", "#2b2b34"],
  ["--primary-bg", "#f4f4f5"],
  ["--primary-ink", "#0b0b0d"],
  ["--primary-hover", "#ffffff"],
  ["--ok", "#34d399"],
  ["--ok-soft", "rgba(52, 211, 153, 0.12)"],
  ["--ok-line", "rgba(52, 211, 153, 0.32)"],
  ["--warn", "#f59e0b"],
  ["--warn-soft", "rgba(245, 158, 11, 0.12)"],
  ["--warn-line", "rgba(245, 158, 11, 0.36)"],
  ["--bad", "#f87171"],
  ["--bad-soft", "rgba(248, 113, 113, 0.12)"],
  ["--bad-line", "rgba(248, 113, 113, 0.35)"],
  ["--shadow-card", "0 12px 36px rgba(0, 0, 0, 0.42), 0 1px 0 rgba(255, 255, 255, 0.03) inset"],
  ["--shadow-hero", "0 24px 60px rgba(0, 0, 0, 0.6), 0 1px 0 rgba(255, 255, 255, 0.05) inset"],
  ["--shadow-modal", "0 28px 80px rgba(0, 0, 0, 0.72)"],
  ["--glass", "rgba(11, 11, 13, 0.8)"],
  ["--wire", "#4a4a56"],
  ["--wire-active", "#a1a1aa"],
  ["--wire-glow", "#f4f4f5"],
  ["--skel-a", "#18181c"],
  ["--skel-b", "#24242b"],
  ["--radius-sm", "8px"],
  ["--radius-md", "12px"],
  ["--radius-lg", "18px"],
  ["--sans", '"Inter", "IBM Plex Sans Thai", -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI Variable", "Noto Sans Thai", system-ui, sans-serif'],
  ["--mono", 'ui-monospace, SFMono-Regular, "SF Mono", "JetBrains Mono", Menlo, Consolas, monospace'],
  ["--ease", "cubic-bezier(0.22, 1, 0.36, 1)"],
  ["--spring", "cubic-bezier(0.34, 1.56, 0.64, 1)"],
] as const;

const LIGHT = [
  ["--bg", "#f4f5f7"],
  ["--dot", "rgba(15, 23, 42, 0.08)"],
  ["--surface", "#ffffff"],
  ["--surface-hover", "#fafafb"],
  ["--well", "#f1f2f5"],
  ["--control", "#eceef2"],
  ["--control-hover", "#e2e5eb"],
  ["--control-active", "#d7dbe3"],
  ["--ink", "#111215"],
  ["--ink-2", "#52525b"],
  ["--dim", "#71717a"],
  ["--line", "#e2e4e9"],
  ["--line-strong", "#c8ccd4"],
  ["--line-dash", "#cfd3dc"],
  ["--primary-bg", "#141417"],
  ["--primary-ink", "#ffffff"],
  ["--primary-hover", "#27272d"],
  ["--ok", "#059669"],
  ["--ok-soft", "rgba(5, 150, 105, 0.1)"],
  ["--ok-line", "rgba(5, 150, 105, 0.32)"],
  ["--warn", "#d97706"],
  ["--warn-soft", "rgba(217, 119, 6, 0.1)"],
  ["--warn-line", "rgba(217, 119, 6, 0.38)"],
  ["--bad", "#dc2626"],
  ["--bad-soft", "rgba(220, 38, 38, 0.09)"],
  ["--bad-line", "rgba(220, 38, 38, 0.35)"],
  ["--shadow-card", "0 6px 20px rgba(15, 23, 42, 0.05), 0 1px 2px rgba(15, 23, 42, 0.04)"],
  ["--shadow-hero", "0 18px 46px rgba(15, 23, 42, 0.09), 0 2px 6px rgba(15, 23, 42, 0.04)"],
  ["--shadow-modal", "0 24px 64px rgba(15, 23, 42, 0.18)"],
  ["--glass", "rgba(244, 245, 247, 0.85)"],
  ["--wire", "#b8bdc7"],
  ["--wire-active", "#52525b"],
  ["--wire-glow", "#111215"],
  ["--skel-a", "#e8eaef"],
  ["--skel-b", "#f3f4f7"],
] as const;

const root = process.cwd();
const siteCss = readFileSync(resolve(root, "src/styles/tokens.css"), "utf8");

function block(css: string, selector: string): string {
  const start = css.indexOf(`${selector} {`);
  if (start === -1) throw new Error(`missing block ${selector}`);
  const open = css.indexOf("{", start);
  const close = css.indexOf("}", open);
  return css.slice(open + 1, close);
}

function tokens(css: string): Map<string, string> {
  const map = new Map<string, string>();
  for (const match of css.matchAll(/(--[a-z0-9-]+):\s*([^;]+);/g)) {
    map.set(match[1], match[2].trim());
  }
  return map;
}

// The hub's split stylesheet (internal/server/ui/styles/tokens.css + fonts/) is
// still uncommitted on some branches; when the checkout has only the older
// monolithic app.css the hub comparisons are skipped rather than failing CI.
function hubTokens(): { dark: Map<string, string>; light: Map<string, string>; css: string } | null {
  const candidates = ["../internal/server/ui/app.css", "../internal/server/ui/styles/tokens.css"];
  for (const rel of candidates) {
    let css = "";
    try {
      css = readFileSync(resolve(root, rel), "utf8");
    } catch {
      continue;
    }
    if (!css.includes("--sans") || !css.includes('data-theme="light"')) continue;
    try {
      return { dark: tokens(block(css, ":root")), light: tokens(block(css, ':root[data-theme="light"]')), css };
    } catch {
      continue;
    }
  }
  return null;
}

const hub = hubTokens();
const hubFontsDir = resolve(root, "../internal/server/ui/fonts");

function fontFaces(css: string) {
  return [...css.matchAll(/@font-face\s*\{([^}]*)\}/g)].map((m) => {
    const body = m[1];
    const get = (name: string) => new RegExp(`${name}:\\s*([^;]+);`).exec(body)?.[1]?.trim() ?? "";
    return {
      family: get("font-family"),
      weight: get("font-weight"),
      style: get("font-style"),
      src: get("src"),
      range: get("unicode-range"),
    };
  });
}

describe("tokens.css", () => {
  it("holds the hub's dark and light token values verbatim", () => {
    const dark = tokens(block(siteCss, ":root"));
    const light = tokens(block(siteCss, ':root[data-theme="light"]'));
    for (const [key, value] of SITE) expect(dark.get(key), `dark ${key}`).toBe(value);
    for (const [key, value] of LIGHT) expect(light.get(key), `light ${key}`).toBe(value);
    expect(dark.size).toBe(SITE.length);
    expect(light.size).toBe(LIGHT.length);
  });

  it.skipIf(!hub)("keeps the font stacks, easing and spring identical to the hub", () => {
    if (!hub) return;
    const site = tokens(block(siteCss, ":root"));
    for (const key of ["--sans", "--mono", "--ease", "--spring"]) {
      expect(site.get(key), key).toBe(hub.dark.get(key));
    }
  });

  it.skipIf(!hub)("declares eight font faces with the hub's weights and unicode ranges", () => {
    if (!hub) return;
    const site = fontFaces(siteCss);
    const hubFaces = fontFaces(hub.css);
    expect(site).toHaveLength(8);
    expect(hubFaces.length).toBeGreaterThanOrEqual(8);
    expect(site.map((f) => [f.weight, f.range])).toEqual(hubFaces.slice(0, 8).map((f) => [f.weight, f.range]));
    expect(new Set(site.map((f) => f.weight))).toEqual(new Set(["400", "500", "600", "700"]));
    for (const face of site) {
      expect(['"Inter"', '"IBM Plex Sans Thai"']).toContain(face.family);
      expect(face.src).toMatch(/^url\("\/modelmux\/fonts\/[a-z0-9-]+\.woff2"\) format\("woff2"\)$/);
    }
  });

  it("copies every referenced font file and its licence from the hub", () => {
    for (const face of fontFaces(siteCss)) {
      const file = /\/modelmux\/fonts\/([a-z0-9-]+\.woff2)/.exec(face.src)?.[1];
      expect(file).toBeTruthy();
      const siteFont = readFileSync(resolve(root, "static/fonts", file!));
      if (existsSync(hubFontsDir)) {
        const hubFont = readFileSync(resolve(hubFontsDir, file!));
        expect(siteFont.equals(hubFont), file).toBe(true);
      }
    }
    const license = readFileSync(resolve(root, "static/fonts/OFL.txt"), "utf8");
    expect(license).toContain("SIL OPEN FONT LICENSE");
  });

  it("uses no hex colour outside tokens.css in the stylesheet layers", () => {
    for (const file of ["base.css", "components.css", "layout.css", "landing.css", "docs.css"]) {
      const css = readFileSync(resolve(root, "src/styles", file), "utf8");
      expect(css.match(/#[0-9a-fA-F]{3,8}\b/g) ?? [], file).toEqual([]);
    }
  });
});
