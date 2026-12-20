# Builds the modelmux app icon from the shipped favicon mark.
#
# Brand: the favicon's three white bars on #E0452A, scaled from its 32px
# geometry (7/8/18/3.5/1.75 -> *32). The PNG master is 1024px; the .ico packs
# PNG-compressed entries from 16 to 256 so Windows Explorer has every size it
# asks for without scaling a single bitmap.
#
# Run from the repo root: pwsh -File scripts/make-icon.ps1
Add-Type -AssemblyName System.Drawing

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$outDir = Join-Path $root 'docs\assets'
New-Item -ItemType Directory -Force -Path $outDir | Out-Null

function New-RoundedPath([float]$x, [float]$y, [float]$w, [float]$h, [float]$r) {
    $d = $r * 2
    $p = New-Object System.Drawing.Drawing2D.GraphicsPath
    $p.AddArc($x, $y, $d, $d, 180, 90)
    $p.AddArc($x + $w - $d, $y, $d, $d, 270, 90)
    $p.AddArc($x + $w - $d, $y + $h - $d, $d, $d, 0, 90)
    $p.AddArc($x, $y + $h - $d, $d, $d, 90, 90)
    $p.CloseFigure()
    return $p
}

function New-IconBitmap([int]$size) {
    $bmp = New-Object System.Drawing.Bitmap($size, $size, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
    $g.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
    $g.Clear([System.Drawing.Color]::Transparent)
    $s = $size / 1024.0

    $bg = New-RoundedPath 0 0 $size $size (240 * $s)
    $bgBrush = New-Object System.Drawing.SolidBrush ([System.Drawing.ColorTranslator]::FromHtml('#E0452A'))
    $g.FillPath($bgBrush, $bg)

    # The favicon's bars, with the same opacities: full, 0.75, 0.55.
    $bars = @(
        @{ x = 224; y = 256; w = 576; h = 112; a = 255 },
        @{ x = 224; y = 456; w = 576; h = 112; a = 191 },
        @{ x = 224; y = 656; w = 352; h = 112; a = 140 }
    )
    foreach ($b in $bars) {
        $bar = New-RoundedPath ($b.x * $s) ($b.y * $s) ($b.w * $s) ($b.h * $s) (56 * $s)
        $brush = New-Object System.Drawing.SolidBrush ([System.Drawing.Color]::FromArgb($b.a, 255, 255, 255))
        $g.FillPath($brush, $bar)
        $brush.Dispose()
        $bar.Dispose()
    }

    $g.Dispose()
    $bg.Dispose()
    $bgBrush.Dispose()
    return $bmp
}

$sizes = 16, 24, 32, 48, 64, 128, 256
$pngs = @{}
foreach ($size in $sizes) {
    $bmp = New-IconBitmap $size
    $ms = New-Object System.IO.MemoryStream
    $bmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
    $pngs[$size] = $ms.ToArray()
    $bmp.Dispose()
    $ms.Dispose()
}

# The master PNG at 1024 doubles as the store/listing image.
$master = New-IconBitmap 1024
$master.Save((Join-Path $outDir 'icon-1024.png'), [System.Drawing.Imaging.ImageFormat]::Png)
$master.Dispose()

# ICO container: PNG-compressed entries (Vista and later read these; Explorer
# asks for 16/32/48/256 and gets a real bitmap for each).
$icoPath = Join-Path $outDir 'modelmux.ico'
$fs = [System.IO.File]::Create($icoPath)
$bw = New-Object System.IO.BinaryWriter($fs)
$bw.Write([UInt16]0)                 # reserved
$bw.Write([UInt16]1)                 # type: icon
$bw.Write([UInt16]$sizes.Count)      # image count
$offset = 6 + (16 * $sizes.Count)
foreach ($size in $sizes) {
    $data = $pngs[$size]
    $dim = if ($size -ge 256) { 0 } else { $size }
    $bw.Write([Byte]$dim)
    $bw.Write([Byte]$dim)
    $bw.Write([Byte]0)               # palette size
    $bw.Write([Byte]0)               # reserved
    $bw.Write([UInt16]1)             # colour planes
    $bw.Write([UInt16]32)            # bits per pixel
    $bw.Write([UInt32]$data.Length)
    $bw.Write([UInt32]$offset)
    $offset += $data.Length
}
foreach ($size in $sizes) {
    $bw.Write($pngs[$size])
}
$bw.Flush()
$bw.Close()
$fs.Close()

Write-Output ("icon-1024.png {0:N0} bytes" -f (Get-Item (Join-Path $outDir 'icon-1024.png')).Length)
Write-Output ("modelmux.ico {0:N0} bytes, {1} sizes: {2}" -f (Get-Item $icoPath).Length, $sizes.Count, ($sizes -join ','))
