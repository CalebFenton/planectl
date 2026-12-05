# Install planectl from a GitHub release on Windows, in PowerShell:
#
#   irm https://raw.githubusercontent.com/CalebFenton/planectl/master/install.ps1 | iex
#
# $env:PLANECTL_VERSION picks a release, such as v0.1.0 (default: the latest).
# $env:PLANECTL_INSTALL_DIR picks the directory
# (default: %LOCALAPPDATA%\Programs\planectl), which goes on the user's PATH.
# No administrator rights needed.
#
# The script block keeps its variables out of the caller's session, and a
# download cut short runs nothing.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # Windows PowerShell downloads slowly while it draws progress
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $repo = 'CalebFenton/planectl'
    $dir = if ($env:PLANECTL_INSTALL_DIR) { $env:PLANECTL_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\planectl' }
    $cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($cpu) {
        'AMD64' { 'amd64' }
        'ARM64' { 'arm64' }
        default { throw "planectl install: no release for $cpu; build from source: go install github.com/$repo@latest" }
    }
    $base = if ($env:PLANECTL_VERSION) { "https://github.com/$repo/releases/download/$env:PLANECTL_VERSION" } else { "https://github.com/$repo/releases/latest/download" }
    $archive = "planectl_windows_$arch.zip"

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ([IO.Path]::GetRandomFileName())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Invoke-WebRequest -UseBasicParsing -Uri "$base/$archive" -OutFile "$tmp\$archive"
        Invoke-WebRequest -UseBasicParsing -Uri "$base/checksums.txt" -OutFile "$tmp\checksums.txt"

        $want = Get-Content "$tmp\checksums.txt" | Where-Object { ($_ -split '\s+')[1] -eq $archive } | ForEach-Object { ($_ -split '\s+')[0] }
        $got = (Get-FileHash -Algorithm SHA256 "$tmp\$archive").Hash
        if (-not $want -or $got -ne $want) { throw "planectl install: $archive does not match checksums.txt; nothing was installed" }

        Expand-Archive -Path "$tmp\$archive" -DestinationPath "$tmp\x"
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        Copy-Item -Force "$tmp\x\planectl.exe" "$dir\planectl.exe"
    } finally {
        Remove-Item -Recurse -Force $tmp
    }
    Write-Host "Installed $(& "$dir\planectl.exe" --version) to $dir\planectl.exe"

    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (($userPath -split ';') -notcontains $dir) {
        $newPath = if ($userPath) { "$($userPath.TrimEnd(';'));$dir" } else { $dir }
        [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
        Write-Host "Added $dir to your PATH; terminals opened from now on find planectl."
    }
    if (($env:Path -split ';') -notcontains $dir) { $env:Path += ";$dir" }
    Write-Host 'Next: planectl auth login https://YOUR-PLANE-HOST/YOUR-WORKSPACE'
}
