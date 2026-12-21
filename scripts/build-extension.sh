#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
src="$root/extension"
out="$src/dist"
files=(manifest.json popup.html popup.js options.html options.js extract.js lib.js style.css)

rm -rf "$out"
for target in chromium firefox; do
  mkdir -p "$out/$target"
  for f in "${files[@]}"; do cp "$src/$f" "$out/$target/$f"; done
done

node -e '
const fs = require("fs");
const m = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
m.browser_specific_settings = { gecko: { id: "{6f1c2a9e-3b4d-4e8a-9c71-2d5b8e0f4a13}", strict_min_version: "128.0" } };
fs.writeFileSync(process.argv[2], JSON.stringify(m, null, 2) + "\n");
' "$src/manifest.json" "$out/firefox/manifest.json"

for target in chromium firefox; do
  (cd "$out/$target" && zip -qrX "../artifold-$target.zip" .)
done
echo "$out/artifold-chromium.zip"
echo "$out/artifold-firefox.zip"
