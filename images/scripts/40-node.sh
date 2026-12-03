#!/usr/bin/env bash
set -euo pipefail

if [ "${INSTALL_NODE}" != "true" ]; then
  exit 0
fi

name="node-v${NODE_VERSION}-linux-${SPOTLANE_ARCH}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

curl -fsSL --retry 5 "https://nodejs.org/dist/v${NODE_VERSION}/${name}.tar.xz" -o "$tmp/node.tar.xz"
echo "${NODE_SHA256}  $tmp/node.tar.xz" | sha256sum --check --strict -

rm -rf /opt/node
install -d -m 0755 /opt/node
tar -xJf "$tmp/node.tar.xz" -C /opt/node --strip-components=1 --no-same-owner
rm -rf /opt/node/share/doc /opt/node/share/man /opt/node/README.md /opt/node/CHANGELOG.md

for bin in /opt/node/bin/*; do
  ln -sf "$bin" "/usr/local/bin/$(basename "$bin")"
done

node --version
npm --version
