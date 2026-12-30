<#
.SYNOPSIS
  Build SynAck release binaries for Windows (amd64 / 386), Linux (amd64), and optionally Fyne GUI / Android APK.
.DESCRIPTION
  Produces standalone portable packages (data/ folder next to exe) into .\dist\.
  Windows 7 SP1 note: Go 1.21+ dropped Win7 syscall support; pass -GoExe pointing to a Win7-compatible
  Go toolchain (e.g. Go 1.20.x or go-win7) when building Win7 release artifacts.
#>
param(
    [string]$Version = "0.1.0",
    [string]$GoExe = "$env:USERPROFILE\tools\go\bin\go.exe",
    [switch]$WithGUI
)

$ErrorActionPreference = "Stop"
$RepoRoot = Split-Path -Parent $PSScriptRoot
Set-Location $RepoRoot

if (-not (Test-Path $GoExe)) {
    $GoExe = "go"
}

$Dist = Join-Path $RepoRoot "dist"
New-Item -ItemType Directory -Force -Path $Dist | Out-Null

$LdFlags = "-s -w"

Write-Host "=== Building Windows amd64 (CLI/Core) ==="
$env:GOOS = "windows"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"
& $GoExe build -trimpath -ldflags $LdFlags -o (Join-Path $Dist "synack-cli-$Version-windows-amd64.exe") ./cmd/synack

Write-Host "=== Building Windows 386 (32-bit CLI/Core) ==="
$env:GOOS = "windows"; $env:GOARCH = "386"; $env:CGO_ENABLED = "0"
& $GoExe build -trimpath -ldflags $LdFlags -o (Join-Path $Dist "synack-cli-$Version-windows-386.exe") ./cmd/synack

Write-Host "=== Building Linux amd64 (CLI/Core) ==="
$env:GOOS = "linux"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"
& $GoExe build -trimpath -ldflags $LdFlags -o (Join-Path $Dist "synack-cli-$Version-linux-amd64") ./cmd/synack

if ($WithGUI -and (Test-Path (Join-Path $RepoRoot "cmd\synack-gui"))) {
    Write-Host "=== Building Windows amd64 Fyne GUI ==="
    $zigDir = "$env:USERPROFILE\tools\zig-windows-x86_64-0.14.0"
    if (Test-Path "$zigDir\zig.exe") {
        $env:PATH = "$zigDir;$env:PATH"
        $env:CC = "zig cc -target x86_64-windows-gnu"
        $env:CXX = "zig c++ -target x86_64-windows-gnu"
    }
    $env:GOOS = "windows"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "1"
    & $GoExe build -trimpath -tags no_emoji -ldflags "-s -w -H=windowsgui" -o (Join-Path $Dist "synack-$Version-windows-amd64.exe") ./cmd/synack-gui

    # Package portable zip (contains exe + portable.flag + LICENSE + README.md + THIRD-PARTY-NOTICES.md)
    $PortDir = Join-Path $Dist "synack-$Version-windows-amd64-portable"
    New-Item -ItemType Directory -Force -Path $PortDir | Out-Null
    Copy-Item (Join-Path $Dist "synack-$Version-windows-amd64.exe") (Join-Path $PortDir "synack.exe") -Force
    New-Item -ItemType File -Force -Path (Join-Path $PortDir "portable.flag") | Out-Null
    Copy-Item "LICENSE","README.md","THIRD-PARTY-NOTICES.md" $PortDir -Force
    $ZipOut = Join-Path $Dist "synack-$Version-windows-amd64-portable.zip"
    if (Test-Path $ZipOut) { Remove-Item $ZipOut -Force }
    $CleanPortableFiles = @(
        (Join-Path $PortDir "synack.exe"),
        (Join-Path $PortDir "portable.flag"),
        (Join-Path $PortDir "LICENSE"),
        (Join-Path $PortDir "README.md"),
        (Join-Path $PortDir "THIRD-PARTY-NOTICES.md")
    )
    Compress-Archive -Path $CleanPortableFiles -DestinationPath $ZipOut
    Write-Host "Portable package created: $ZipOut"

    # Build Windows installer if Inno Setup (ISCC.exe) is installed
    $isccExe = $null
    $isccCmd = Get-Command iscc -ErrorAction SilentlyContinue
    if ($isccCmd) {
        $isccExe = $isccCmd.Source
    } else {
        foreach ($cand in @("D:\GeminiWork\tools\inno\ISCC.exe", "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe", "${env:ProgramFiles}\Inno Setup 6\ISCC.exe")) {
            if (Test-Path $cand) { $isccExe = $cand; break }
        }
    }
    if ($isccExe) {
        Write-Host "=== Building Windows amd64 Installer (Inno Setup) ==="
        $issPath = Join-Path $PSScriptRoot "synack-installer.iss"
        & $isccExe "/DAppVersion=$Version" "/DArch=amd64" "/DBinaryPath=$(Join-Path $Dist "synack-$Version-windows-amd64.exe")" $issPath
    } else {
        Write-Host "[Info] Inno Setup (ISCC.exe) not found locally; skipping Windows setup .exe (built automatically in GitHub Actions)."
    }
}

Write-Host "=== SHA256 Checksums ==="
Get-ChildItem $Dist -File | ForEach-Object {
    $h = (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()
    $mb = [math]::Round($_.Length / 1MB, 2)
    Write-Host ("{0}  {1} ({2} MB)" -f $h, $_.Name, $mb)
}
