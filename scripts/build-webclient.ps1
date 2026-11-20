# Builds the IronRDP browser client and copies it into web\dist (embedded into the exe).
# Needs: git, Node.js (LTS), Rust (rustup) + wasm-pack.  Follows the upstream web-client README;
# if upstream changes its build steps, follow its README (web-client/iron-svelte-client).
$ErrorActionPreference = "Stop"
$root = Split-Path $PSScriptRoot -Parent
$work = Join-Path $env:TEMP "IronRDP-src"
if (Test-Path $work) { git -C $work pull } else { git clone --depth 1 https://github.com/Devolutions/IronRDP $work }

Push-Location (Join-Path $work "web-client")
try {
  foreach ($d in "iron-remote-desktop", "iron-remote-desktop-rdp") {
    Push-Location $d; npm install; npm run build --if-present; Pop-Location
  }
  Push-Location "iron-svelte-client"; npm install; npm run build; Pop-Location
} finally { Pop-Location }

$out = Join-Path $work "web-client\iron-svelte-client\build\browser"
if (-not (Test-Path $out)) { throw "build output not found: $out (check upstream README)" }
$dist = Join-Path $root "web\dist"
Remove-Item "$dist\*" -Recurse -Force -ErrorAction SilentlyContinue
Copy-Item "$out\*" $dist -Recurse -Force
Copy-Item (Join-Path $root "web\custom\*") $dist -Recurse -Force
Write-Host "Copied client to $dist. Now: go build -ldflags='-s -w' -o webrdp-agent.exe ."
