import { GITHUB_URL } from "#lib/nav.ts";

// The release a page of this version links to. The names are the ones
// .github/workflows/build.yml uploads: a file renamed there is a dead link
// here, which test/install.test.ts catches.
export function releaseFiles(version: string) {
  const at = (name: string) => `${GITHUB_URL}/releases/download/v${version}/${name}`;
  return {
    page: `${GITHUB_URL}/releases/tag/v${version}`,
    checksums: at("SHA256SUMS.txt"),
    windowsSetup: at("modelmux-setup.exe"),
    windowsExe: at("modelmux-windows-amd64.exe"),
    linuxDeb: at(`modelmux_${version}_amd64.deb`),
    linuxTar: at("modelmux-linux-amd64-portable.tar.gz"),
    linuxArm: at("modelmux-linux-arm64"),
    macArm: at("modelmux-darwin-arm64"),
    macIntel: at("modelmux-darwin-amd64"),
  };
}
