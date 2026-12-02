#!/bin/sh
# Install Camoufox for webplug (macOS) and drop its bundled font set.
#
# Why drop the fonts: Camoufox ships ~1,500 font files (2 GB) and registers every one of them each time the
# browser starts, which costs about 6 seconds. Without them it starts in under 1 second and pages still render
# with the system fonts. Trade-off: the browser's font list becomes your OS's, not Camoufox's spoofed one. That
# is irrelevant for logging in to Slack, but may matter on sites that fingerprint fonts.
# Keep them with: KEEP_FONTS=1 sh scripts/install-camoufox.sh
#
# Needs: gh (GitHub CLI), unzip. Installs into ${WEBPLUG_HOME:-~/.webplug}/camoufox.
set -eu

[ "$(uname -s)" = Darwin ] || { echo "This script supports macOS only. See the README for other systems." >&2; exit 1; }
case "$(uname -m)" in
  arm64) arch=arm64 ;;
  x86_64) arch=x86_64 ;;
  *) echo "unsupported CPU: $(uname -m)" >&2; exit 1 ;;
esac
command -v gh >/dev/null || { echo "gh (GitHub CLI) is required" >&2; exit 1; }

dest="${WEBPLUG_HOME:-$HOME/.webplug}/camoufox"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

tag=$(gh release view -R daijro/camoufox --json tagName -q .tagName)
echo "Downloading Camoufox $tag ($arch)..."
gh release download "$tag" -R daijro/camoufox -p "camoufox-*-mac.$arch.zip" -D "$tmp"

echo "Unpacking into $dest ..."
mkdir -p "$dest"
unzip -q -o "$tmp"/camoufox-*.zip -d "$dest"

fonts="$dest/Camoufox.app/Contents/Resources/fonts"
if [ -z "${KEEP_FONTS:-}" ] && [ -d "$fonts" ]; then
  echo "Dropping the bundled fonts (see the comment at the top of this script)..."
  rm -rf "$fonts"
  mkdir "$fonts"
fi
echo "Done: $dest/Camoufox.app/Contents/MacOS/camoufox"
