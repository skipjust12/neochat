#!/usr/bin/env bash
set -euo pipefail
version=$(awk '$1 == "go" {print $2}' go.mod)
if ! go version 2>/dev/null | grep -q "go$version "; then
  temp=$(mktemp -d)
  trap 'rm -rf "$temp"' EXIT
  curl -fsSL --retry 3 "https://go.dev/dl/go$version.linux-amd64.tar.gz" -o "$temp/go.tar.gz"
  echo "9849f4e04ee35303714e34fbc3ac8ab44ea3e448a95aa182f91e3b9b79c710ec  $temp/go.tar.gz" | sha256sum -c -
  tar -xzf "$temp/go.tar.gz" -C "$temp"
  export PATH="$temp/go/bin:$PATH"
fi
out=.vercel/output/functions/app.func
mkdir -p "$out" .vercel/output/static
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$out/neochat" ./cmd/server
chmod 755 "$out/neochat"
cp -R configs prompts "$out/"
node_modules/.bin/esbuild deploy/handler.mjs --platform=node --target=node24 --bundle --format=cjs --outfile="$out/handler.cjs"
echo 'module.exports = module.exports.default;' >> "$out/handler.cjs"
cat > "$out/.vc-config.json" <<'JSON'
{
  "runtime":"nodejs24.x", "handler":"handler.cjs", "launcherType":"Nodejs",
  "shouldAddHelpers":false, "supportsResponseStreaming":true, "maxDuration":300
}
JSON
echo '{"version":3,"routes":[{"src":"/(.*)","dest":"/app"}]}' > .vercel/output/config.json
