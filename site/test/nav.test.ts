import { describe, expect, it } from "vitest";
import { navFor, GITHUB_URL } from "#lib/nav.ts";
import { dict } from "#lib/i18n/index.ts";

describe("navFor landing", () => {
  it("has exactly Features, Quickstart and Docs in English", () => {
    const nav = navFor("en", "landing", "/modelmux/");
    expect(nav.primary).toEqual([
      { href: "#features", label: "Features" },
      { href: "#install", label: "Install" },
      { href: "#quickstart", label: "Quickstart" },
      { href: "/modelmux/docs/", label: "Docs" },
    ]);
    expect(nav.controls).toEqual({ github: GITHUB_URL, other: "th", otherHref: "/modelmux/th/" });
  });

  it("has exactly the same three in Thai, with Thai labels and the Thai docs URL", () => {
    const nav = navFor("th", "landing", "/modelmux/th/");
    const t = dict("th");
    expect(nav.primary).toEqual([
      { href: "#features", label: t.nav.features },
      { href: "#install", label: t.nav.install },
      { href: "#quickstart", label: t.nav.quickstart },
      { href: "/modelmux/th/docs/", label: t.nav.docs },
    ]);
    expect(nav.controls.other).toBe("en");
    expect(nav.controls.otherHref).toBe("/modelmux/");
  });
});

describe("navFor docs", () => {
  it("has exactly one item, Docs, current only on the docs index", () => {
    expect(navFor("en", "docs", "/modelmux/docs/").primary).toEqual([
      { href: "/modelmux/docs/", label: "Docs", current: true },
    ]);
    expect(navFor("en", "docs", "/modelmux/docs/cli/").primary).toEqual([
      { href: "/modelmux/docs/", label: "Docs", current: false },
    ]);
    expect(navFor("th", "docs", "/modelmux/th/docs/agents/").primary).toEqual([
      { href: "/modelmux/th/docs/", label: "เอกสาร", current: false },
    ]);
    expect(navFor("th", "docs", "/modelmux/th/docs/").controls.otherHref).toBe("/modelmux/docs/");
    expect(navFor("en", "docs", "/modelmux/docs/security/").controls.otherHref).toBe(
      "/modelmux/th/docs/security/",
    );
  });

  it("never lists a doc page in the header menu", () => {
    for (const lang of ["en", "th"] as const) {
      for (const section of ["landing", "docs"] as const) {
        const pathname = lang === "en" ? "/modelmux/docs/" : "/modelmux/th/docs/";
        const hrefs = navFor(lang, section, pathname).primary.map((item) => item.href);
        for (const forbidden of ["install", "cli", "agents", "security"]) {
          expect(hrefs.some((href) => href.includes(`/docs/${forbidden}`))).toBe(false);
        }
        expect(hrefs.length).toBe(section === "landing" ? 4 : 1);
      }
    }
  });

  it("points GitHub at the one allowed external URL", () => {
    expect(GITHUB_URL).toBe("https://github.com/Mikedev115/modelmux");
    expect(navFor("en", "landing", "/modelmux/").controls.github).toBe(GITHUB_URL);
  });
});
