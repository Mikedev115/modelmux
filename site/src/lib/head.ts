import { BASE_PATH } from "#lib/base.ts";
import { dict, LANG_TAG, OG_LOCALE, type Lang } from "#lib/i18n/index.ts";
import { absoluteUrl, DOC_KEYS, docHref, homeHref, type DocSlug } from "#lib/route.ts";

export type HeadPage = "home" | "docs";

export type Head = {
  title: string;
  description: string;
  canonical: string;
  alternates: { hreflang: string; href: string }[];
  ogLocale: string;
  image: string;
  imageAlt: string;
};

const OG_IMAGE = absoluteUrl(`${BASE_PATH}/og.png`);

// One language is declared as an alternate of the other on every page; the
// x-default points at English.
export function buildHead(lang: Lang, page: HeadPage, slug: DocSlug = ""): Head {
  const t = dict(lang);
  const hrefFor = (l: Lang) => (page === "docs" ? docHref(l, slug) : homeHref(l));
  const meta = page === "docs" ? t.meta.docs[DOC_KEYS[slug]] : t.meta.home;
  const english = absoluteUrl(hrefFor("en"));
  return {
    title: meta.title,
    description: meta.description,
    canonical: absoluteUrl(hrefFor(lang)),
    alternates: [
      { hreflang: LANG_TAG.en, href: english },
      { hreflang: LANG_TAG.th, href: absoluteUrl(hrefFor("th")) },
      { hreflang: "x-default", href: english },
    ],
    ogLocale: OG_LOCALE[lang],
    image: OG_IMAGE,
    imageAlt: t.meta.ogAlt,
  };
}
