#!/usr/bin/env bash
# Build the Linux installers, leaving in dist/linux/:
#
#   modelmux_<version>_amd64.deb              the installer: /usr/bin/modelmux
#   modelmux-linux-amd64-portable.tar.gz      one modelmux/ folder plus the
#                                             marker the future updater reads
#
# Run from anywhere in WSL or any Linux:  bash installer/linux/build.sh
#
# Needs Go (cross-compiling from Windows is not needed: GOOS=linux is set
# here) and dpkg-deb. No Docker: the binary is static Go with CGO off.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
arch=${ARCH:-amd64}
version=$(sed -n 's/.*const Version = "\([0-9.]*\)".*/\1/p' "$root/internal/cli/cli.go" | tr -d '\r')
if [ -z "$version" ]; then
  echo "no version in internal/cli/cli.go" >&2
  exit 1
fi

out="$root/dist/linux"
mkdir -p "$out"
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

cd "$root"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags "-s -w" \
  -o "$stage/modelmux" ./cmd/modelmux

# Portable tarball: one folder the user owns, with the marker that says it
# may be replaced in place (the modelmux counterpart of Aetox's
# .aetox-portable; the updater will read it, nothing reads it today).
mkdir -p "$stage/tar/modelmux"
install -m 0755 "$stage/modelmux" "$stage/tar/modelmux/modelmux"
: > "$stage/tar/modelmux/.modelmux-portable"
tar -C "$stage/tar" --owner=0 --group=0 --numeric-owner \
  -czf "$out/modelmux-linux-$arch-portable.tar.gz" modelmux

# .deb: the binary on PATH plus its licence. Root owns it, so there is no
# self-update inside the .deb — the future update card points at the release.
deb="$stage/deb"
install -d "$deb/DEBIAN" "$deb/usr/bin" "$deb/usr/share/doc/modelmux"
install -m 0755 "$stage/modelmux" "$deb/usr/bin/modelmux"
install -m 0644 installer/linux/copyright "$deb/usr/share/doc/modelmux/copyright"
size=$(du -sk --exclude=DEBIAN "$deb" | cut -f1)
sed -e "s/@VERSION@/$version/" -e "s/@ARCH@/$arch/" -e "s/@SIZE@/$size/" \
  installer/linux/control.in > "$deb/DEBIAN/control"
dpkg-deb --root-owner-group -Zxz --build "$deb" "$out/modelmux_${version}_${arch}.deb"
dpkg-deb --info "$out/modelmux_${version}_${arch}.deb" >/dev/null

echo "built in $out:"
ls -l "$out"
