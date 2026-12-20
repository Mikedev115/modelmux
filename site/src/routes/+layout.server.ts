import { VERSION } from "#lib/version.ts";

// Read once at build time from internal/cli/cli.go; the footer prints it.
export function load() {
  return { version: VERSION };
}
