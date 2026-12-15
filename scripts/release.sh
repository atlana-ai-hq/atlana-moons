#!/bin/sh
# Builds the release archives for a version, as the GitHub releases carry
# them: moons_<version>_<os>_<arch> and moons_<os>_<arch> (for the
# "latest" download links), each with the binary and README.md, plus
# checksums.txt.
#
#   scripts/release.sh 0.2.0 dist
set -eu
version=${1:?usage: scripts/release.sh <version without v> <out dir>}
out=${2:?usage: scripts/release.sh <version without v> <out dir>}
rm -rf "$out"
mkdir -p "$out"
for p in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64; do
	os=${p%/*}
	arch=${p#*/}
	name=moons_${os}_${arch}
	exe=moons
	[ "$os" = windows ] && exe=moons.exe
	mkdir -p "$out/$name"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
		-ldflags "-X github.com/atlana-ai-hq/atlana-moons/internal/cli.Version=$version" \
		-o "$out/$name/$exe" ./cmd/moons
	cp README.md "$out/$name/"
	(
		cd "$out"
		if [ "$os" = windows ]; then
			zip -qr "moons_${version}_${os}_${arch}.zip" "$name"
			cp "moons_${version}_${os}_${arch}.zip" "$name.zip"
		else
			tar czf "moons_${version}_${os}_${arch}.tar.gz" "$name"
			cp "moons_${version}_${os}_${arch}.tar.gz" "$name.tar.gz"
		fi
		rm -rf "$name"
	)
done
# The moons-setup pack (US-53): the skill AI agents install to set up moons.
tar czf "$out/moons-setup_${version}.tar.gz" -C packs moons-setup
(cd "$out" && sha256sum moons_*.tar.gz moons_*.zip moons-setup_*.tar.gz 2>/dev/null > checksums.txt || shasum -a 256 moons_*.tar.gz moons_*.zip moons-setup_*.tar.gz > checksums.txt)
