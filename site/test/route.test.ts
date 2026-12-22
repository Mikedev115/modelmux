import { describe, expect, it } from "vitest";
import { docHref, routeOf, type DocSlug } from "#lib/route.ts";

describe("routeOf", () => {
  it("maps the two landing pages", () => {
    expect(routeOf("/modelmux/")).toEqual({ lang: "en", section: "landing" });
    expect(routeOf("/modelmux/th/")).toEqual({ lang: "th", section: "landing" });
  });

  it("maps the fixed docs table in both languages", () => {
    const slugs: DocSlug[] = ["", "install", "cli", "agents", "security"];
    for (const slug of slugs) {
      const tail = slug === "" ? "" : `${slug}/`;
      expect(routeOf(`/modelmux/docs/${tail}`)).toEqual({ lang: "en", section: "docs", slug });
      expect(routeOf(`/modelmux/th/docs/${tail}`)).toEqual({ lang: "th", section: "docs", slug });
    }
  });

  it("returns null for paths outside the fixed page table", () => {
    expect(routeOf("/modelmux/nope/")).toBeNull();
    expect(routeOf("/modelmux/docs/extra/")).toBeNull();
    expect(routeOf("/modelmux/docs/cli/extra/")).toBeNull();
    expect(routeOf("/modelmux/en/")).toBeNull();
    expect(routeOf("/elsewhere/")).toBeNull();
  });
});

describe("docHref", () => {
  it("builds every docs URL under the base path", () => {
    expect(docHref("en", "")).toBe("/modelmux/docs/");
    expect(docHref("en", "install")).toBe("/modelmux/docs/install/");
    expect(docHref("en", "cli")).toBe("/modelmux/docs/cli/");
    expect(docHref("en", "agents")).toBe("/modelmux/docs/agents/");
    expect(docHref("en", "security")).toBe("/modelmux/docs/security/");
    expect(docHref("th", "")).toBe("/modelmux/th/docs/");
    expect(docHref("th", "cli")).toBe("/modelmux/th/docs/cli/");
    expect(docHref("th", "agents")).toBe("/modelmux/th/docs/agents/");
    expect(docHref("th", "security")).toBe("/modelmux/th/docs/security/");
  });
});
