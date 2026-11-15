param([Parameter(Mandatory = $true)][string]$Destination)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
[IO.Directory]::CreateDirectory($Destination) | Out-Null

# The source PNG is rendered from resources/branding/yourun-rabbit.svg.
$sourcePath = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\..\resources\branding\yourun-rabbit.png'))
$sourceImage = [Drawing.Image]::FromFile($sourcePath)
try {
    $assets = @{ 'StoreLogo.png' = 50; 'Square44x44Logo.png' = 44; 'Square150x150Logo.png' = 150 }
    foreach ($scale in @(200, 400)) {
        $assets["StoreLogo.scale-$scale.png"] = 50 * $scale / 100
        $assets["Square44x44Logo.scale-$scale.png"] = 44 * $scale / 100
        $assets["Square150x150Logo.scale-$scale.png"] = 150 * $scale / 100
    }
    # The shell requires explicit unplated variants even when the PNG and
    # manifest background are transparent. Include both shell themes.
    foreach ($size in @(16, 20, 24, 30, 32, 36, 40, 44, 48, 60, 64, 72, 80, 96, 256)) {
        foreach ($form in @('', '_altform-unplated', '_altform-lightunplated')) {
            $assets["Square44x44Logo.targetsize-$size$form.png"] = $size
        }
    }
    foreach ($asset in $assets.GetEnumerator()) {
        $size = [int]$asset.Value
        $bitmap = [Drawing.Bitmap]::new($size, $size, [Drawing.Imaging.PixelFormat]::Format32bppArgb)
        $graphics = [Drawing.Graphics]::FromImage($bitmap)
        try {
            $graphics.CompositingQuality = [Drawing.Drawing2D.CompositingQuality]::HighQuality
            $graphics.InterpolationMode = [Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
            $graphics.PixelOffsetMode = [Drawing.Drawing2D.PixelOffsetMode]::HighQuality
            $graphics.Clear([Drawing.Color]::Transparent)
            $graphics.DrawImage($sourceImage, [Drawing.Rectangle]::new(0, 0, $size, $size))
            $bitmap.Save((Join-Path $Destination $asset.Key), [Drawing.Imaging.ImageFormat]::Png)
        } finally {
            $graphics.Dispose()
            $bitmap.Dispose()
        }
    }
} finally {
    $sourceImage.Dispose()
}
