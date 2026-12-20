import { BASE_PATH } from "#lib/base.ts";
import type { Lang } from "#lib/i18n/index.ts";

// The base path comes off first: with paths.base set, every prerendered URL
// arrives as /modelmux/th/... rather than /th/....
export function stripBase(pathname: string): string {
  if (BASE_PATH && (pathname === BASE_PATH || pathname.startsWith(`${BASE_PATH}/`))) {
    const rest = pathname.slice(BASE_PATH.length);
    return rest === "" ? "/" : rest;
  }
  return pathname;
}

export function langOf(pathname: string): Lang {
  const rest = stripBase(pathname);
  return rest === "/th" || rest.startsWith("/th/") ? "th" : "en";
}

function withTrailingSlash(path: string): string {
  const rooted = path.startsWith("/") ? path : `/${path}`;
  return rooted.endsWith("/") ? rooted : `${rooted}/`;
}

// The same page in the other language. /modelmux/th/docs/cli/ <-> /modelmux/docs/cli/
// and /modelmux/ <-> /modelmux/th/.
export function switchPath(pathname: string, to: Lang): string {
  let rest = stripBase(pathname);
  if (rest === "/th") rest = "/";
  else if (rest.startsWith("/th/")) rest = rest.slice(3);
  rest = withTrailingSlash(rest);
  const target = to === "th" ? (rest === "/" ? "/th/" : `/th${rest}`) : rest;
  return `${BASE_PATH}${target}`;
}
