#!/usr/bin/env bash
# Writes the site's PNGs from the two SVG sources in site/assets.
# Needs rsvg-convert (librsvg) and ImageMagick's magick. Running it twice
# changes no bytes: PNG time and text chunks are left out.
set -euo pipefail

cd "$(dirname "$0")/../site/assets"

for tool in rsvg-convert magick; do
  command -v "$tool" >/dev/null || { echo "logo-export: $tool is not installed" >&2; exit 1; }
done

dark='#050b1c'
png_opts=(-strip -define png:exclude-chunks=date,time,tEXt,zTXt,iTXt)

render() { # render <svg> <size> <out>
  rsvg-convert -w "$2" -h "$2" "$1" | magick - "${png_opts[@]}" "PNG32:$3"
}

# 16 and 32 px use the simplified mark; texture turns to mud that small.
for s in 16 32; do render logo-small.svg "$s" "logo-$s.png"; done

# iOS fills transparency with black, so the touch icon gets the dark backdrop.
rsvg-convert -w 160 -h 160 logo.svg |
  magick -size 180x180 "xc:$dark" - -gravity center -composite "${png_opts[@]}" PNG24:apple-touch-icon.png

# Social preview (1200x630): a card with the moon, the name and what moons does.
# It is also the repo's social preview on GitHub (uploaded by hand: there is no API).
rsvg-convert -w 1200 -h 630 social.svg | magick - -background "$dark" -flatten "${png_opts[@]}" PNG24:social.png

echo "logo-export: wrote logo-16.png logo-32.png apple-touch-icon.png social.png"
