import { describe, expect, it } from "vitest";
import { langOf, switchPath } from "#lib/lang.ts";

describe("langOf", () => {
  it("reads the language after stripping the base path", () => {
    expect(langOf("/modelmux/")).toBe("en");
    expect(langOf("/modelmux/docs/cli/")).toBe("en");
    expect(langOf("/modelmux/th/")).toBe("th");
    expect(langOf("/modelmux/th/docs/cli/")).toBe("th");
    expect(langOf("/modelmux/th")).toBe("th");
    expect(langOf("/modelmux/thx/")).toBe("en");
  });
});

describe("switchPath", () => {
  it("swaps the language and keeps the page and trailing slash", () => {
    expect(switchPath("/modelmux/th/docs/cli/", "en")).toBe("/modelmux/docs/cli/");
    expect(switchPath("/modelmux/docs/cli/", "th")).toBe("/modelmux/th/docs/cli/");
    expect(switchPath("/modelmux/", "th")).toBe("/modelmux/th/");
    expect(switchPath("/modelmux/th/", "en")).toBe("/modelmux/");
    expect(switchPath("/modelmux/th", "en")).toBe("/modelmux/");
    expect(switchPath("/modelmux/docs/agents/", "th")).toBe("/modelmux/th/docs/agents/");
    expect(switchPath("/modelmux/th/docs/security/", "en")).toBe("/modelmux/docs/security/");
  });

  it("keeps the language when it is already the target", () => {
    expect(switchPath("/modelmux/docs/", "en")).toBe("/modelmux/docs/");
    expect(switchPath("/modelmux/th/docs/", "th")).toBe("/modelmux/th/docs/");
  });
});
