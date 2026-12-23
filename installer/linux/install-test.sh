#!/usr/bin/env bash
# Install the built .deb and the tarball in clean containers of the distros
# modelmux says it runs on, and check each one the way a user's machine would:
# apt resolves Depends, /usr/bin/modelmux is on PATH, the binary runs, the
# tarball unpacks with its portable marker, and removing the package leaves
# nothing behind.
#
#   bash installer/linux/install-test.sh                 # every distro below
#   bash installer/linux/install-test.sh ubuntu:24.04    # just one
#
# Needs a finished installer/linux/build.sh (dist/linux/) and Docker.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
dist="$root/dist/linux"
deb=$(ls "$dist"/modelmux_*_amd64.deb 2>/dev/null | sort -V | tail -1)
tgz="$dist/modelmux-linux-amd64-portable.tar.gz"
if [ -z "$deb" ] || [ ! -f "$tgz" ]; then
  echo "no .deb or tarball in $dist — run installer/linux/build.sh first" >&2
  exit 1
fi

if [ $# -eq 0 ]; then
  set -- ubuntu:22.04 ubuntu:24.04 debian:12 debian:13
fi

fail=0
for image in "$@"; do
  echo "=== $image"
  if docker run --rm \
    -e DEBIAN_FRONTEND=noninteractive \
    -v "$dist:/dist:ro" \
    "$image" bash -c '
      set -euo pipefail
      deb=$(ls /dist/modelmux_*_amd64.deb | sort -V | tail -1)
      apt-get update -qq >/dev/null
      # apt, not dpkg -i: Depends has to resolve from the distro archive alone.
      apt-get install -y -qq --no-install-recommends "$deb" >/dev/null
      test -x /usr/bin/modelmux
      test -f /usr/share/doc/modelmux/copyright
      modelmux -version
      modelmux help | grep -q "modelmux \[serve\]"
      # The tarball runs from a folder the user owns, with nothing installed.
      mkdir -p /tmp/p && tar -C /tmp/p -xzf /dist/modelmux-linux-amd64-portable.tar.gz
      test -x /tmp/p/modelmux/modelmux
      test -f /tmp/p/modelmux/.modelmux-portable
      /tmp/p/modelmux/modelmux -version
      apt-get remove -y -qq modelmux >/dev/null
      test ! -e /usr/bin/modelmux
      echo "ok: $(dpkg-deb -f "$deb" Version) on $(. /etc/os-release; echo $PRETTY_NAME)"
    '; then :; else
    echo "FAILED: $image"
    fail=1
  fi
done
exit $fail
