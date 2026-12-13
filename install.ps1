# MW4W - installer.
#   powershell -ExecutionPolicy Bypass -File install.ps1 [-NoStart] [-KeepWallpaper] [-ReplaceExplorer] [-Repair]
#   -ReplaceExplorer: MW4W becomes the Windows shell instead of explorer.exe (from the next sign-in)
#   -Repair: overwrite every pack file and rebuild the caches (settings.json and the wallpaper stay)
param([switch]$NoStart, [switch]$KeepWallpaper, [switch]$ReplaceExplorer, [switch]$Repair)

$ErrorActionPreference = 'Stop'
$Repo = $PSScriptRoot
$Glzr = Join-Path $env:USERPROFILE '.glzr'
$Pack = Join-Path $Glzr 'zebar\mw4w'
$GlazeExe = Join-Path $env:ProgramFiles 'glzr.io\GlazeWM\glazewm.exe'
$ZebarExe = Join-Path $env:ProgramFiles 'glzr.io\Zebar\zebar.exe'
$Walls = Join-Path $env:USERPROFILE 'Pictures\Wallpapers'
$AlacrittyExe = Join-Path $env:ProgramFiles 'Alacritty\alacritty.exe'
function Step($m) { Write-Host "==> $m" -ForegroundColor Cyan }
function Write-Utf8($path, $text) { [IO.File]::WriteAllText($path, $text, (New-Object Text.UTF8Encoding $false)) }

if ([Environment]::OSVersion.Version.Build -lt 22000) { Write-Warning 'Windows 10 detected: window borders and corners need Windows 11.' }

# LTSC / IoT / Server editions ship without the Store, so without winget (App Installer):
# install it from its GitHub release (dependencies first: VCLibs, UI.Xaml).
if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
  Step 'winget missing (LTSC/IoT?): installing App Installer from GitHub'
  $ProgressPreference = 'SilentlyContinue'
  [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
  $tmp = Join-Path $env:TEMP 'mw4w-winget'; New-Item -ItemType Directory -Force $tmp | Out-Null
  $base = 'https://github.com/microsoft/winget-cli/releases/latest/download'
  Invoke-WebRequest "$base/DesktopAppInstaller_Dependencies.zip" -OutFile "$tmp\deps.zip" -UseBasicParsing
  Invoke-WebRequest "$base/Microsoft.DesktopAppInstaller_8wekyb3d8bbwe.msixbundle" -OutFile "$tmp\winget.msixbundle" -UseBasicParsing
  Expand-Archive "$tmp\deps.zip" "$tmp\deps" -Force
  Get-ChildItem "$tmp\deps" -Recurse -Filter *.appx | Where-Object { $_.FullName -match '\\x64\\' } | ForEach-Object { Add-AppxPackage $_.FullName -ErrorAction SilentlyContinue }
  Add-AppxPackage "$tmp\winget.msixbundle"
  $env:Path += ";$env:LOCALAPPDATA\Microsoft\WindowsApps"
  if (-not (Get-Command winget -ErrorAction SilentlyContinue)) { throw 'winget is missing and could not be installed: install "App Installer" (github.com/microsoft/winget-cli/releases), then run this again' }
}

Step 'Dependencies (GlazeWM, Zebar)'
foreach ($d in @(@{ id = 'glzr-io.glazewm'; exe = $GlazeExe }, @{ id = 'glzr-io.zebar'; exe = $ZebarExe })) {
  if (Test-Path $d.exe) { Write-Host "    $($d.id) ok" }
  else { winget install --id $d.id -e --silent --accept-package-agreements --accept-source-agreements; if (-not (Test-Path $d.exe)) { throw "Failed to install $($d.id)" } }
}

Step 'WebView2 runtime (MW4W Files)'
$wv = 'SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}', 'SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
if ($wv | ForEach-Object { "HKLM:\$_"; "HKCU:\$_" } | Where-Object { (Get-ItemProperty $_ -ErrorAction SilentlyContinue).pv -notin $null, '', '0.0.0.0' }) { Write-Host '    WebView2 ok' }
else {
  winget install --id Microsoft.EdgeWebView2Runtime -e --silent --accept-package-agreements --accept-source-agreements
  if ($LASTEXITCODE) { Write-Warning 'WebView2 runtime install failed: MW4W Files will not open' }
}

Step 'Terminal: PowerShell 7, JetBrainsMono Nerd Font'
# full path: GlazeWM-started terminals keep the pre-install PATH until the next sign-in
$PwshExe = (Get-Command pwsh -ErrorAction SilentlyContinue).Source
if (-not $PwshExe) {
  winget install --id Microsoft.PowerShell -e --silent --accept-package-agreements --accept-source-agreements
  # winget picks the MSI (Program Files) or, on some editions, the MSIX (WindowsApps alias)
  $PwshExe = (Join-Path $env:ProgramFiles 'PowerShell\7\pwsh.exe'), (Join-Path $env:LOCALAPPDATA 'Microsoft\WindowsApps\pwsh.exe') | Where-Object { Test-Path $_ } | Select-Object -First 1
  if (-not $PwshExe) { $PwshExe = $null; Write-Warning 'PowerShell 7 install failed, staying on Windows PowerShell' }
} else { Write-Host '    Microsoft.PowerShell ok' }
$fontKeys = 'HKLM:\Software\Microsoft\Windows NT\CurrentVersion\Fonts', 'HKCU:\Software\Microsoft\Windows NT\CurrentVersion\Fonts'
if ($fontKeys | Where-Object { (Get-ItemProperty $_ -ErrorAction SilentlyContinue).PSObject.Properties.Name -like 'JetBrainsMono NF*' }) { Write-Host '    JetBrainsMono NF ok' }
else {
  winget install --id DEVCOM.JetBrainsMonoNerdFont -e --silent --accept-package-agreements --accept-source-agreements
  if ($LASTEXITCODE) { Write-Warning 'JetBrainsMono Nerd Font install failed: terminal icons show as boxes' }
}

Step 'Backup of existing configs'
$stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
foreach ($f in "$Glzr\glazewm\config.yaml", "$Glzr\zebar\settings.json") {
  if ((Test-Path $f) -and -not (Select-String -Path $f -Pattern 'MW4W|"mw4w"' -Quiet)) { Copy-Item $f "$f.bak-$stamp"; Write-Host "    $f -> .bak-$stamp" }
}

Step "Installing widget pack -> $Pack"
New-Item -ItemType Directory -Force $Pack | Out-Null
# a running exe can't be replaced (winmask and its serve worker come back with "mw4w.ps1 startup" below)
Get-Process mw4w-files, winmask -ErrorAction SilentlyContinue | Stop-Process -Force
# settings.json (user) and cache/ survive reinstalls. /R /W: a locked file fails fast instead of 1M retries.
# -Repair: /IS /IT copy files robocopy thinks unchanged too; cache/ is rebuilt (state.json keeps the wallpaper)
$force = if ($Repair) { '/IS', '/IT' } else { @() }
if ($Repair) { Get-ChildItem (Join-Path $Pack 'cache') -Exclude state.json -ErrorAction SilentlyContinue | Remove-Item -Recurse -Force -ErrorAction SilentlyContinue }
robocopy (Join-Path $Repo 'pack') $Pack /E /R:3 /W:1 /NFL /NDL /NJH /NJS /NP @force /XF settings.json /XD cache | Out-Null
if ($LASTEXITCODE -ge 8) { throw "robocopy failed ($LASTEXITCODE)" }
if (Test-Path (Join-Path $Repo 'VERSION')) { Copy-Item (Join-Path $Repo 'VERSION') $Pack -Force }  # MW4W-Setup --update compares with it

$settingsPath = Join-Path $Pack 'settings.json'
if (-not (Test-Path $settingsPath)) {
  Step 'Detecting default apps'
  $browser = 'msedge'
  $prog = (Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\Shell\Associations\UrlAssociations\https\UserChoice' -ErrorAction SilentlyContinue).ProgId
  if ($prog) {
    $cmd = (Get-ItemProperty "Registry::HKEY_CLASSES_ROOT\$prog\shell\open\command" -ErrorAction SilentlyContinue).'(default)'
    if ($cmd -match '^"([^"]+\.exe)"' -or $cmd -match '^(\S+\.exe)') { $browser = $Matches[1] }
  }
  $terminal = if (Test-Path $AlacrittyExe) { $AlacrittyExe } elseif (Get-Command wt -ErrorAction SilentlyContinue) { 'wt' } elseif ($PwshExe) { $PwshExe } else { 'powershell' }
  Write-Host "    terminal=$terminal browser=$browser"
  Write-Utf8 $settingsPath (@{ apps = @{ terminal = $terminal; browser = $browser; files = (Join-Path $Pack 'bin\mw4w-files.exe'); calculator = 'calc' } } | ConvertTo-Json)
}

Step "Wallpapers -> $Walls"
New-Item -ItemType Directory -Force $Walls | Out-Null
Get-ChildItem (Join-Path $Repo 'wallpapers') | Where-Object { -not (Test-Path (Join-Path $Walls $_.Name)) } | Copy-Item -Destination $Walls
# Keep the user's current wallpaper selectable in the picker.
$cur = (Get-ItemProperty 'HKCU:\Control Panel\Desktop').WallPaper
if ($cur -and (Test-Path $cur) -and -not $cur.StartsWith($Walls, 'OrdinalIgnoreCase')) {
  $dst = Join-Path $Walls ('previous-' + (Split-Path $cur -Leaf))
  if (-not (Test-Path $dst)) { Copy-Item $cur $dst }
}

Step 'Zebar: start the MW4W bar on launch'
$zs = Join-Path $Glzr 'zebar\settings.json'
# Popups start hidden ("preload") so they open instantly later.
$popups = foreach ($w in 'launcher', 'power', 'wallpaper', 'keybinds', 'settings', 'island', 'quick') { @{ pack = 'mw4w'; widget = $w; preset = 'preload' } }
Write-Utf8 $zs (@{
    '$schema'      = 'https://github.com/glzr-io/zebar/raw/v3.3.1/resources/settings-schema.json'
    startupConfigs = @(@{ pack = 'mw4w'; widget = 'bar'; preset = 'default' }, @{ pack = 'mw4w'; widget = 'dock'; preset = 'default' }) + $popups
  } | ConvertTo-Json -Depth 4)

$alaCfg = Join-Path $env:APPDATA 'alacritty\alacritty.toml'
if ((Test-Path $AlacrittyExe) -and -not (Test-Path $alaCfg)) {
  Step "Alacritty config -> $alaCfg"
  New-Item -ItemType Directory -Force (Split-Path $alaCfg) | Out-Null
  $t = Get-Content (Join-Path $Repo 'pack\alacritty.toml') -Raw
  if ($PwshExe) { $t += "`n[terminal.shell]`nprogram = '$PwshExe'`n" }
  Write-Utf8 $alaCfg $t
}

# fastfetch greets every interactive pwsh. Only pwsh: Windows PowerShell's default
# execution policy (Restricted) would print an error for a new profile instead.
$pwshProfile = Join-Path ([Environment]::GetFolderPath('MyDocuments')) 'PowerShell\Microsoft.PowerShell_profile.ps1'
if ($PwshExe) {
  Step 'fastfetch on terminal start'
  # winget's portable install dir: until the next sign-in, terminals started by GlazeWM keep the old PATH
  $ffDir = Join-Path $env:LOCALAPPDATA 'Microsoft\WinGet\Packages\Fastfetch-cli.Fastfetch_Microsoft.Winget.Source_8wekyb3d8bbwe'
  if (-not ((Get-Command fastfetch -ErrorAction SilentlyContinue) -or (Test-Path $ffDir))) {
    winget install --id Fastfetch-cli.Fastfetch -e --silent --accept-package-agreements --accept-source-agreements
    # an elevated run may not install portable packages per user: machine scope (Program Files\WinGet\Links, on PATH)
    if ($LASTEXITCODE) { winget install --id Fastfetch-cli.Fastfetch -e --silent --scope machine --accept-package-agreements --accept-source-agreements }
    if ($LASTEXITCODE) { Write-Warning 'fastfetch install failed, skipping the greeting' }
  }
  $ffCfg = Join-Path $env:USERPROFILE '.config\fastfetch\config.jsonc'
  if (-not (Test-Path $ffCfg)) {
    New-Item -ItemType Directory -Force (Split-Path $ffCfg) | Out-Null
    Copy-Item (Join-Path $Repo 'pack\fastfetch.jsonc') $ffCfg
  }
  if (-not ((Test-Path $pwshProfile) -and (Select-String -Path $pwshProfile -Pattern '>>> MW4W fastfetch' -SimpleMatch -Quiet))) {
    New-Item -ItemType Directory -Force (Split-Path $pwshProfile) | Out-Null
    # -NonInteractive shells (scripts, tools) stay quiet
    Add-Content $pwshProfile @"

# >>> MW4W fastfetch
`$ffDir = '$ffDir'
if ((Test-Path `$ffDir) -and (`$env:Path -notlike "*`$ffDir*")) { `$env:Path += ";`$ffDir" }
if ((Get-Command fastfetch -ErrorAction SilentlyContinue) -and -not ([Environment]::GetCommandLineArgs() -match '^-NonI')) { fastfetch }
# <<< MW4W fastfetch
"@
  }
}

# GlazeWM cloaks other workspaces like virtual desktops, so Firefox/Zen open an
# external link in a new window (Zen: plus a tab in the old one). Keep one window.
$pref = 'user_pref("widget.prefer_windows_on_current_virtual_desktop", false);'
foreach ($p in Get-ChildItem "$env:APPDATA\zen\Profiles", "$env:APPDATA\Mozilla\Firefox\Profiles" -Directory -ErrorAction SilentlyContinue) {
  $uj = Join-Path $p.FullName 'user.js'
  if (-not ((Test-Path $uj) -and (Select-String -Path $uj -Pattern 'prefer_windows_on_current_virtual_desktop' -Quiet))) { Add-Content $uj $pref }
}

Step 'Theme + GlazeWM config'
$mw4w = Join-Path $Pack 'scripts\mw4w.ps1'
$state = Join-Path $Pack 'cache\state.json'
$hasWallpaper = (Test-Path $state) -and (Get-Content $state -Raw | ConvertFrom-Json).wallpaper
if ($KeepWallpaper -or $hasWallpaper) { & powershell -NoProfile -ExecutionPolicy Bypass -File $mw4w colors }
else { & powershell -NoProfile -ExecutionPolicy Bypass -File $mw4w wallpaper (Join-Path $Walls 'mw4w-aurora.jpg') }
if ($LASTEXITCODE) { throw 'mw4w.ps1 failed, see cache\error.log' }
& powershell -NoProfile -ExecutionPolicy Bypass -File $mw4w thumbs

# upgrade: the file manager was Explorer before MW4W Files existed
$u = Get-Content $settingsPath -Raw | ConvertFrom-Json
if ($u.apps -and $u.apps.files -eq 'explorer') {
  $u.apps.files = Join-Path $Pack 'bin\mw4w-files.exe'
  Write-Utf8 $settingsPath ($u | ConvertTo-Json -Depth 8)
}

if ($ReplaceExplorer) {
  Step 'MW4W replaces explorer.exe as the shell (next sign-in)'
  & powershell -NoProfile -ExecutionPolicy Bypass -File $mw4w shell on
}

Step 'Autostart (GlazeWM starts Zebar + helpers)'
& powershell -NoProfile -ExecutionPolicy Bypass -File $mw4w autostart  # a logon task: the Run key comes ~100 s late
# upgrade from the ML4W name: it started GlazeWM a second time
Remove-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' 'ML4W-GlazeWM' -ErrorAction SilentlyContinue

if (-not $NoStart) {
  Step 'Starting'
  # GlazeWM inherits this PATH: without winget's fresh entries its "shell-exec zebar" freezes it behind an error dialog
  $env:Path = [Environment]::GetEnvironmentVariable('Path', 'Machine') + ';' + [Environment]::GetEnvironmentVariable('Path', 'User')
  if (Get-Process glazewm -ErrorAction SilentlyContinue) {
    & powershell -NoProfile -ExecutionPolicy Bypass -File $mw4w bar-restart
    & (Join-Path $env:ProgramFiles 'glzr.io\GlazeWM\cli\glazewm.exe') command wm-reload-config | Out-Null
    # what GlazeWM's startup_commands would run: the new winmask (it kills the old one), MW4W Files, media loop
    & powershell -NoProfile -ExecutionPolicy Bypass -File $mw4w startup
  } else {
    Get-Process zebar -ErrorAction SilentlyContinue | Stop-Process -Force
    Start-Process $GlazeExe
  }
}

Write-Host ''
Write-Host 'MW4W installed.' -ForegroundColor Green
Write-Host '  SUPER+CTRL+K  keybindings      SUPER+CTRL+Enter  app launcher'
Write-Host '  SUPER+CTRL+S  settings         SUPER+CTRL+W      wallpapers'
Write-Host '  SUPER+Enter   terminal         SUPER+CTRL+Q      power menu'
