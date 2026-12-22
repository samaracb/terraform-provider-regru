#!/usr/bin/env bash
# Package the checked-out SamaraCB fork for a Terraform filesystem mirror.
set -euo pipefail
version=${1:?Pass a version, e.g. 1.0.3}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
export TZ=UTC LC_ALL=C
unset ZIPOPT
commit=$(git rev-parse HEAD)
date=$(git show -s --format=%cI HEAD)
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
binary=terraform-provider-regru_v$version
archive=terraform-provider-regru_${version}_linux_amd64.zip
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -trimpath -buildvcs=false \
  -ldflags "-s -w -X terraform-provider-regru/version.Version=$version -X terraform-provider-regru/version.Commit=$commit -X terraform-provider-regru/version.Date=$date" \
  -o "$stage/$binary" .
cp LICENSE LICENSE-APACHE "$stage/"
(
  cd "$stage"
  chmod 755 "$binary"
  chmod 644 LICENSE LICENSE-APACHE
  touch -d "$date" "$binary" LICENSE LICENSE-APACHE
  zip -qX "$archive" "$binary" LICENSE LICENSE-APACHE
)
mkdir -p dist
mv "$stage/$archive" dist/
(cd dist && sha256sum "$archive" | tee "terraform-provider-regru_${version}_SHA256SUMS")
