import { existsSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { releaseFiles } from "#lib/release.ts";
import { VERSION } from "#lib/version.ts";

const REPO = resolve(process.cwd(), "..");
const read = (file: string) => readFileSync(resolve(REPO, file), "utf8").replace(/\r\n/g, "\n");

// Every file name the release job uploads, worked out from the scripts that
// name them.
function uploaded(): Set<string> {
  const yml = read(".github/workflows/build.yml");
  const names = new Set<string>();
  for (const m of yml.matchAll(/- goos: (\w+)\n\s+goarch: (\w+)\n(?:.*\n)*?\s+ext: (\S+)/g)) {
    names.add(`modelmux-${m[1]}-${m[2]}${m[3] === '""' ? "" : m[3]}`);
  }
  if (yml.includes("dist/modelmux-setup.exe")) names.add("modelmux-setup.exe");
  if (yml.includes("> SHA256SUMS.txt")) names.add("SHA256SUMS.txt");
  const linux = read("installer/linux/build.sh");
  if (linux.includes("modelmux_${version}_${arch}.deb")) names.add(`modelmux_${VERSION}_amd64.deb`);
  if (linux.includes("modelmux-linux-$arch-portable.tar.gz")) names.add("modelmux-linux-amd64-portable.tar.gz");
  return names;
}

describe("install section", () => {
  it("links only to files the release job uploads", () => {
    const names = uploaded();
    const { page, ...files } = releaseFiles(VERSION);
    expect(page).toBe(`https://github.com/Mikedev115/modelmux/releases/tag/v${VERSION}`);
    for (const url of Object.values(files)) {
      expect(url).toMatch(new RegExp(`/releases/download/v${VERSION}/[^/]+$`));
      expect([...names], url).toContain(url.split("/").pop());
    }
  });

  it("puts every download on both landing pages", () => {
    for (const page of ["index.html", "th/index.html"]) {
      const file = resolve(process.cwd(), "build", page);
      expect(existsSync(file), `${page} is missing: run pnpm build first`).toBe(true);
      const html = readFileSync(file, "utf8");
      for (const url of Object.values(releaseFiles(VERSION))) expect(html, `${page}: ${url}`).toContain(`href="${url}"`);
    }
  });

  it("names downloads in the guides and READMEs that the release has", () => {
    const names = uploaded();
    for (const file of ["README.md", "README.th.md", "docs/install.md", "docs/install.th.md"]) {
      const found = [...read(file).matchAll(/releases\/latest\/download\/([\w.-]+)/g)].map((m) => m[1]);
      expect(found.length, file).toBeGreaterThan(0);
      for (const name of found) expect([...names], `${file}: ${name}`).toContain(name);
    }
    for (const file of ["docs/install.md", "docs/install.th.md"]) {
      expect(read(file), file).toContain(`modelmux_${VERSION}_amd64.deb`);
    }
  });
});
