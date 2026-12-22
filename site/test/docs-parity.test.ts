import { existsSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const REPO = resolve(process.cwd(), "..");

const PAIRS: [string, string][] = [
  ["README.md", "README.th.md"],
  ["docs/install.md", "docs/install.th.md"],
  ["docs/cli.md", "docs/cli.th.md"],
  ["docs/agents.md", "docs/agents.th.md"],
  ["SECURITY.md", "SECURITY.th.md"],
];

type Fence = { lang: string; body: string };

// Independent regex/line parser, deliberately not importing the site's renderer.
function parse(md: string): { fences: Fence[]; text: string } {
  const fences: Fence[] = [];
  const kept: string[] = [];
  let open = false;
  let lang = "";
  let body: string[] = [];
  for (const line of md.split(/\r?\n/)) {
    if (line.startsWith("```")) {
      if (open) {
        fences.push({ lang, body: body.join("\n") });
        open = false;
      } else {
        open = true;
        lang = line.slice(3).trim();
        body = [];
      }
      continue;
    }
    if (open) body.push(line);
    else kept.push(line);
  }
  return { fences, text: kept.join("\n") };
}

function headings(text: string): { h1: number; h2: number; h3: number } {
  const counts = { h1: 0, h2: 0, h3: 0 };
  for (const line of text.split("\n")) {
    if (/^#\s/.test(line)) counts.h1 += 1;
    else if (/^##\s/.test(line)) counts.h2 += 1;
    else if (/^###\s/.test(line)) counts.h3 += 1;
  }
  return counts;
}

function tables(text: string): number[][] {
  const rows: number[][] = [];
  let current: number | null = null;
  for (const line of text.split("\n")) {
    if (line.startsWith("|")) {
      if (current === null) {
        rows.push([]);
        current = rows.length - 1;
      }
      rows[current].push(1);
    } else {
      current = null;
    }
  }
  return rows;
}

function inlineCodes(text: string): string[] {
  const tokens: string[] = [];
  for (const match of text.matchAll(/`([^`\n]+)`/g)) {
    tokens.push(match[1].replace(/\.th\.md$/, ".md"));
  }
  return tokens;
}

function multisetDiff(a: string[], b: string[]): { missing: string[]; extra: string[] } {
  const counts = new Map<string, number>();
  for (const item of a) counts.set(item, (counts.get(item) ?? 0) + 1);
  for (const item of b) counts.set(item, (counts.get(item) ?? 0) - 1);
  const missing: string[] = [];
  const extra: string[] = [];
  for (const [item, count] of counts) {
    if (count > 0) missing.push(item.repeat(count));
    if (count < 0) extra.push(item.repeat(-count));
  }
  return { missing: missing.sort(), extra: extra.sort() };
}

describe("docs EN/TH parity", () => {
  it("has the same ordered fenced code block contents", () => {
    for (const [enFile, thFile] of PAIRS) {
      const en = parse(readFileSync(resolve(REPO, enFile), "utf8")).fences;
      const th = parse(readFileSync(resolve(REPO, thFile), "utf8")).fences;
      expect(en.length, `${enFile} vs ${thFile}: fenced code block count`).toBe(th.length);
      for (let i = 0; i < en.length; i += 1) {
        expect(en[i].body, `${enFile} vs ${thFile}: fenced code block #${i + 1} differs`).toBe(th[i].body);
      }
    }
  });

  it("has equal H1, H2 and H3 counts", () => {
    for (const [enFile, thFile] of PAIRS) {
      const en = headings(parse(readFileSync(resolve(REPO, enFile), "utf8")).text);
      const th = headings(parse(readFileSync(resolve(REPO, thFile), "utf8")).text);
      expect(en, `${enFile} vs ${thFile}: heading counts differ`).toEqual(th);
    }
  });

  it("has the same number of tables and rows per table", () => {
    for (const [enFile, thFile] of PAIRS) {
      const en = tables(parse(readFileSync(resolve(REPO, enFile), "utf8")).text).map((rows) => rows.length);
      const th = tables(parse(readFileSync(resolve(REPO, thFile), "utf8")).text).map((rows) => rows.length);
      expect(en, `${enFile} vs ${thFile}: table row counts differ`).toEqual(th);
    }
  });

  it("has the same multiset of inline-code tokens after .th.md normalization", () => {
    for (const [enFile, thFile] of PAIRS) {
      const en = inlineCodes(parse(readFileSync(resolve(REPO, enFile), "utf8")).text);
      const th = inlineCodes(parse(readFileSync(resolve(REPO, thFile), "utf8")).text);
      const diff = multisetDiff(en, th);
      expect(
        diff,
        `${enFile} vs ${thFile}: inline-code tokens differ (missing/extra show repeated characters)`,
      ).toEqual({ missing: [], extra: [] });
    }
  });

  it("points every .th.md link at a file on disk", () => {
    const missing: string[] = [];
    for (const [enFile, thFile] of PAIRS) {
      for (const file of [enFile, thFile]) {
        const { text } = parse(readFileSync(resolve(REPO, file), "utf8"));
        for (const match of text.matchAll(/\]\(([^)\s]+)(?:\s+"[^"]*")?\)/g)) {
          const target = match[1].split("#")[0];
          if (!target.endsWith(".th.md")) continue;
          const atRoot = resolve(REPO, target);
          const nearFile = resolve(REPO, file, "..", target);
          if (!existsSync(atRoot) && !existsSync(nearFile)) {
            missing.push(`${file} -> ${target}`);
          }
        }
      }
    }
    expect(missing, "links whose .th.md target does not exist").toEqual([]);
  });
});
