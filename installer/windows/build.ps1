# Builds the Windows installer: dist/modelmux-setup.exe.
#
#   pwsh -File installer/windows/build.ps1            # builds the exe and the installer
#   pwsh -File installer/windows/build.ps1 -SkipBuild # reuses dist/modelmux-windows-amd64.exe
#
# The version comes from internal/cli/cli.go, the one place it lives, so the
# installer cannot carry a different number from the binary it installs.
# Needs Go on PATH and NSIS (makensis), found on PATH or in its default folder
# C:\Program Files (x86)\NSIS. The build workflow installs NSIS itself.
param(
    [string]$Exe,
    [string]$OutFile,
    [switch]$SkipBuild
)
$ErrorActionPreference = 'Stop'

$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
Push-Location $root
try {
    $cli = Get-Content 'internal/cli/cli.go' -Raw
    if ($cli -notmatch 'const Version = "([^"]+)"') { throw 'no Version constant in internal/cli/cli.go' }
    $version = $Matches[1]
    if ($version -notmatch '^\d+\.\d+\.\d+$') { throw "version $version is not x.y.z; NSIS VIProductVersion needs four numbers" }

    if ($Exe -and -not [System.IO.Path]::IsPathRooted($Exe)) { $Exe = Join-Path $root $Exe }
    if ($OutFile -and -not [System.IO.Path]::IsPathRooted($OutFile)) { $OutFile = Join-Path $root $OutFile }
    if (-not $Exe) {
        $Exe = Join-Path $root 'dist\modelmux-windows-amd64.exe'
        if (-not $SkipBuild) {
            New-Item -ItemType Directory -Force -Path (Split-Path -Parent $Exe) | Out-Null
            go build -trimpath -ldflags '-s -w' -o $Exe ./cmd/modelmux
            if ($LASTEXITCODE -ne 0) { throw "go build failed ($LASTEXITCODE)" }
        }
    }
    if (-not (Test-Path $Exe)) { throw "missing $Exe — build it or drop -SkipBuild" }

    if (-not $OutFile) { $OutFile = Join-Path $root 'dist\modelmux-setup.exe' }
    $OutFile = [System.IO.Path]::GetFullPath($OutFile)
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $OutFile) | Out-Null

    $makensis = (Get-Command makensis -ErrorAction SilentlyContinue).Source
    if (-not $makensis) {
        foreach ($p in @('C:\Program Files (x86)\NSIS\makensis.exe', 'C:\Program Files\NSIS\makensis.exe')) {
            if (Test-Path $p) { $makensis = $p; break }
        }
    }
    if (-not $makensis) { throw 'makensis not found — install NSIS (choco install nsis)' }

    & $makensis /INPUTCHARSET UTF8 "/DVERSION=$version" "/DEXE=$([System.IO.Path]::GetFullPath($Exe))" "/DOUTFILE=$OutFile" 'installer\windows\modelmux.nsi'
    if ($LASTEXITCODE -ne 0) { throw "makensis failed ($LASTEXITCODE)" }
    if (-not (Test-Path $OutFile)) { throw "makensis did not write $OutFile" }
    $size = [math]::Round((Get-Item $OutFile).Length / 1MB, 2)
    Write-Host "built $OutFile ($version, $size MB)"
}
finally {
    Pop-Location
}
