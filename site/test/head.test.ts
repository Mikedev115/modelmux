import { describe, expect, it } from "vitest";
import { buildHead } from "#lib/head.ts";
import { dict } from "#lib/i18n/index.ts";

const ORIGIN = "https://mikedev115.github.io";

describe("buildHead", () => {
  it("builds the English landing head", () => {
    const t = dict("en");
    const head = buildHead("en", "home");
    expect(head.title).toBe(t.meta.home.title);
    expect(head.title).toMatch(/^modelmux — /);
    expect(head.description).toBe(t.meta.home.description);
    expect(head.canonical).toBe(`${ORIGIN}/modelmux/`);
    expect(head.alternates).toEqual([
      { hreflang: "en", href: `${ORIGIN}/modelmux/` },
      { hreflang: "th", href: `${ORIGIN}/modelmux/th/` },
      { hreflang: "x-default", href: `${ORIGIN}/modelmux/` },
    ]);
    expect(head.ogLocale).toBe("en_US");
    expect(head.image).toBe(`${ORIGIN}/modelmux/og.png`);
    expect(head.imageAlt).toBe(t.meta.ogAlt);
  });

  it("builds the Thai landing head with x-default still English", () => {
    const t = dict("th");
    const head = buildHead("th", "home");
    expect(head.title).toBe(t.meta.home.title);
    expect(head.description).toBe(t.meta.home.description);
    expect(head.canonical).toBe(`${ORIGIN}/modelmux/th/`);
    expect(head.alternates).toEqual([
      { hreflang: "en", href: `${ORIGIN}/modelmux/` },
      { hreflang: "th", href: `${ORIGIN}/modelmux/th/` },
      { hreflang: "x-default", href: `${ORIGIN}/modelmux/` },
    ]);
    expect(head.ogLocale).toBe("th_TH");
    expect(head.image).toBe(`${ORIGIN}/modelmux/og.png`);
  });

  it("builds docs heads for every slug in both languages", () => {
    const en = dict("en");
    const th = dict("th");
    expect(buildHead("en", "docs", "").title).toBe("Overview — modelmux docs");
    expect(buildHead("en", "docs", "cli").title).toBe("Command line — modelmux docs");
    expect(buildHead("th", "docs", "agents").title).toBe(th.meta.docs.agents.title);
    expect(buildHead("th", "docs", "security").title).toBe(th.meta.docs.security.title);
    expect(buildHead("en", "docs", "cli").canonical).toBe(`${ORIGIN}/modelmux/docs/cli/`);
    expect(buildHead("th", "docs", "cli").canonical).toBe(`${ORIGIN}/modelmux/th/docs/cli/`);
    expect(buildHead("en", "docs", "cli").alternates).toEqual([
      { hreflang: "en", href: `${ORIGIN}/modelmux/docs/cli/` },
      { hreflang: "th", href: `${ORIGIN}/modelmux/th/docs/cli/` },
      { hreflang: "x-default", href: `${ORIGIN}/modelmux/docs/cli/` },
    ]);
    expect(buildHead("th", "docs", "").description).toBe(th.meta.docs.overview.description);
    expect(buildHead("en", "docs", "security").description).toBe(en.meta.docs.security.description);
  });
});
