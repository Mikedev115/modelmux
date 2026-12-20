import { en } from "./en.ts";
import { th } from "./th.ts";

export type Lang = "en" | "th";
export const LANGS: Lang[] = ["en", "th"];
export const LANG_LABEL: Record<Lang, string> = { en: "English", th: "ไทย" };
export const LANG_CODE: Record<Lang, string> = { en: "EN", th: "TH" };
export const LANG_TAG: Record<Lang, string> = { en: "en", th: "th" };
export const OG_LOCALE: Record<Lang, string> = { en: "en_US", th: "th_TH" };

// English is the root; Thai lives under /th/. Callers prepend BASE_PATH.
export const langPath = (lang: Lang) => (lang === "en" ? "/" : "/th/");

export type Dict = typeof en;

export function dict(lang: Lang): Dict {
  return lang === "th" ? th : en;
}
