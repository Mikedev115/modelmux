import { readFileSync } from "node:fs";
import { resolve } from "node:path";

// The hub binary's version is the site's version. internal/cli/cli.go is the
// one place it lives; this module is imported only from +layout.server.ts, so
// it runs at build time and never ships to the browser.
const cliGo = readFileSync(resolve(process.cwd(), "../internal/cli/cli.go"), "utf8");
const found = /const Version = "([^"]+)"/.exec(cliGo);
if (!found) {
  throw new Error("modelmux version not found: const Version in ../internal/cli/cli.go");
}

export const VERSION: string = found[1];
