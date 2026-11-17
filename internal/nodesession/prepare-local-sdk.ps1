# Local verification only. Do not include the SDK or the linked binary in a release.
[CmdletBinding()] param([Parameter(Mandatory=$true)][string]$Module)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$source = (Resolve-Path -LiteralPath $Module).Path
$cache = Join-Path $repo '.mygo/node-agent-local'
$target = Join-Path $cache 'module'
$pins = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'local-sdk.sha256.json') -Raw | ConvertFrom-Json
foreach ($item in $pins.PSObject.Properties) {
    $file = Join-Path $source $item.Name
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash -ne $item.Value) { throw "Unexpected local SDK input: $($item.Name)" }
}
# Never merge with unknown Go sources, including a stale local module.
if (Test-Path -LiteralPath $target) {
    $existing = Get-ChildItem -LiteralPath $target -Recurse -File -Force
    foreach ($file in $existing) {
        $rel = $file.FullName.Substring($target.Length + 1).Replace('\', '/')
        if ($null -eq $pins.PSObject.Properties[$rel]) { throw "Unexpected file in local SDK: $rel" }
    }
}
foreach ($item in $pins.PSObject.Properties) {
    $to = Join-Path $target $item.Name
    [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($to)) | Out-Null
    [IO.File]::Copy((Join-Path $source $item.Name), $to, $true)
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $to).Hash -ne $item.Value) { throw "Local SDK copy mismatch: $($item.Name)" }
}
# Alternate main-module inputs preserve lazy module loading. No new dependency
# enters the normal build, and preparing the local inputs requires no network.
$mod = Join-Path $cache 'flashmusic.mod'
$sum = Join-Path $cache 'flashmusic.sum'
$extra = [string[]]@('', 'require flashvcp.local/node-agent-go v0.0.0', 'replace flashvcp.local/node-agent-go => ./.mygo/node-agent-local/module', 'require github.com/dlclark/regexp2 v1.11.0 // indirect', 'require github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect')
$utf8 = [Text.UTF8Encoding]::new($false)
[IO.File]::WriteAllLines($mod, [string[]]([IO.File]::ReadAllLines((Join-Path $repo 'go.mod')) + $extra), $utf8)
$sums = [IO.File]::ReadAllLines((Join-Path $repo 'go.sum')) + [IO.File]::ReadAllLines((Join-Path $target 'go.sum'))
[IO.File]::WriteAllLines($sum, [string[]]($sums | Sort-Object -Unique), $utf8)
Write-Output $mod
