import { absoluteUrl } from "#lib/route.ts";
import { docsIndex } from "#lib/docs/index.ts";

export const prerender = true;

export function GET(): Response {
  const en = docsIndex("en");
  const th = docsIndex("th");
  const lines = ["# modelmux docs", ""];
  for (let i = 0; i < en.length; i += 1) {
    const english = en[i];
    const thai = th[i];
    lines.push(
      `- [${english.label}](${absoluteUrl(english.href)}): ${english.description} — [${thai.label}](${absoluteUrl(thai.href)}): ${thai.description}`,
    );
  }
  return new Response(`${lines.join("\n")}\n`, {
    headers: { "content-type": "text/plain; charset=utf-8" },
  });
}
