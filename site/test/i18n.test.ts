import { describe, expect, it } from "vitest";
import { dict, LANGS, type Dict } from "#lib/i18n/index.ts";

function walk(value: unknown, path: string, visit: (path: string, text: string) => void) {
  if (typeof value === "string") {
    visit(path, value);
    return;
  }
  if (Array.isArray(value)) {
    value.forEach((item, i) => walk(item, `${path}[${i}]`, visit));
    return;
  }
  if (value && typeof value === "object") {
    for (const [key, item] of Object.entries(value)) {
      walk(item, path ? `${path}.${key}` : key, visit);
    }
  }
}

function shape(value: unknown): unknown {
  if (typeof value === "string") return "string";
  if (Array.isArray(value)) return value.map(shape);
  if (value && typeof value === "object") {
    return Object.fromEntries(Object.keys(value).sort().map((key) => [key, shape((value as Record<string, unknown>)[key])]));
  }
  return typeof value;
}

describe("dictionaries", () => {
  it("have the same keys and array lengths in every language", () => {
    const en = dict("en");
    for (const lang of LANGS) {
      expect(shape(dict(lang)), lang).toEqual(shape(en));
    }
  });

  it("contain no empty strings", () => {
    for (const lang of LANGS) {
      const missing: string[] = [];
      walk(dict(lang), "", (path, text) => {
        if (text.trim() === "") missing.push(path);
      });
      expect(missing, lang).toEqual([]);
    }
  });

  it("give the landing its six feature cards, three install cards, three quickstart steps and four limits", () => {
    for (const lang of LANGS) {
      const t: Dict = dict(lang);
      expect(t.landing.features.items).toHaveLength(6);
      expect(t.landing.install.systems).toHaveLength(3);
      expect(t.landing.quickstart.steps).toHaveLength(3);
      expect(t.landing.limits.items).toHaveLength(4);
      expect(Object.keys(t.landing.docsCards.items).sort()).toEqual(["agents", "cli", "install", "overview", "security"]);
      expect(Object.keys(t.docsUi.pages).sort()).toEqual(["agents", "cli", "install", "overview", "security"]);
      expect(Object.keys(t.meta.docs).sort()).toEqual(["agents", "cli", "install", "overview", "security"]);
    }
  });

  it("keeps the brief's hero wording in both languages", () => {
    expect(dict("en").landing.hero.h1).toBe(
      "One OpenAI-shaped endpoint in front of every model server you have.",
    );
    expect(dict("en").landing.hero.sub).toBe(
      "Point any OpenAI client at http://<machine>:11435/v1 and it sees every model you can serve, under one address and one key per client.",
    );
    expect(dict("th").landing.hero.h1).toBe("ปลายทางเดียวแบบ OpenAI อยู่หน้าโมเดลเซิร์ฟเวอร์ทุกตัวของคุณ");
    expect(dict("th").landing.hero.sub).toBe(
      "ชี้ client แบบ OpenAI ตัวไหนก็ได้มาที่ http://<machine>:11435/v1 แล้วมันเห็นทุกโมเดลที่คุณให้บริการ ใต้ที่อยู่เดียวและคีย์เดียวต่อ client",
    );
    for (const lang of LANGS) {
      expect(dict(lang).landing.hero.command).toBe("modelmux init -config hub.json");
    }
  });
});
