import { dict, type Lang } from "#lib/i18n/index.ts";
import { switchPath } from "#lib/lang.ts";
import { docHref, routeOf, type Section } from "#lib/route.ts";

export type NavItem = { href: string; label: string; external?: boolean; current?: boolean };

export type NavModel = {
  primary: NavItem[];
  controls: { github: string; other: Lang; otherHref: string };
};

export const GITHUB_URL = "https://github.com/Mikedev115/modelmux";

// The top menu is per section, never one list of every page. The doc
// pages live in the docs sidebar; they never appear here.
export function navFor(lang: Lang, section: Section, pathname: string): NavModel {
  const t = dict(lang);
  const route = routeOf(pathname);
  const primary: NavItem[] =
    section === "docs"
      ? [
          {
            href: docHref(lang, ""),
            label: t.nav.docs,
            current: route?.section === "docs" && (route.slug ?? "") === "",
          },
        ]
      : [
          { href: "#features", label: t.nav.features },
          { href: "#install", label: t.nav.install },
          { href: "#quickstart", label: t.nav.quickstart },
          { href: docHref(lang, ""), label: t.nav.docs },
        ];

  const other: Lang = lang === "en" ? "th" : "en";
  return {
    primary,
    controls: { github: GITHUB_URL, other, otherHref: switchPath(pathname, other) },
  };
}
