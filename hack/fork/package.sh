#!/usr/bin/env bash
# Build the fork's release files into dist/: a tarball and a .deb for Linux
# amd64 and arm64, plus checksums.txt. File names match upstream's, so only the
# owner and version change in a download URL.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/../.."
version="$(tr -d '[:space:]' < VERSION)"
rm -rf dist
mkdir -p dist

for arch in amd64 arm64; do
  work="$(mktemp -d)"
  root="$work/deb"
  mkdir -p "$root/usr/bin" "$root/usr/share/doc/terramate" "$root/DEBIAN"

  for cmd in terramate terramate-ls; do
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
      go build -trimpath -ldflags '-s -w' -o "$root/usr/bin/$cmd" "./cmd/$cmd"
  done
  cp LICENSE "$root/usr/share/doc/terramate/copyright"

  cat > "$root/DEBIAN/control" <<EOF
Package: terramate
Version: $version
Section: utils
Priority: optional
Architecture: $arch
Maintainer: ImIOImI <ImIOImI@users.noreply.github.com>
Homepage: https://github.com/ImIOImI/terramate
Description: Unofficial Terramate build with settable bundle stack ids.
 Not made or supported by Terramate GmbH.
EOF
  chmod -R u=rwX,go=rX "$root"
  dpkg-deb --root-owner-group --build "$root" "dist/terramate_${version}_linux_${arch}.deb" >/dev/null

  name="$arch"
  [[ $arch == amd64 ]] && name=x86_64
  tar -C "$root/usr/bin" --owner=0 --group=0 -czf "dist/terramate_${version}_linux_${name}.tar.gz" \
    terramate terramate-ls -C "$PWD" LICENSE
  rm -rf "$work"
done

(cd dist && sha256sum -- * > "$OLDPWD/checksums.tmp" && mv "$OLDPWD/checksums.tmp" checksums.txt)
