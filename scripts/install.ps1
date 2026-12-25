# tok installer for Windows (PowerShell).
#   iwr -useb https://raw.githubusercontent.com/Kevalgor12/tok-proxy/main/scripts/install.ps1 | iex
# Downloads the standalone tok.exe (no Node required), puts it on PATH, installs hooks.

# A block of its own keeps these variables out of the PowerShell session that runs the script.
& {
  $ErrorActionPreference = 'Stop'
  $PSNativeCommandUseErrorActionPreference = $false
  $ProgressPreference = 'SilentlyContinue' # the progress bar makes the download many times slower

  # Override with $env:TOK_REPO = 'owner/repo' to install from a fork.
  $Repo = if ($env:TOK_REPO) { $env:TOK_REPO } else { 'Kevalgor12/tok-proxy' }

  $Url = "https://github.com/$Repo/releases/latest/download/tok-windows-x64.exe"
  $InstallDir = Join-Path $HOME '.local\bin'
  $Dest = Join-Path $InstallDir 'tok.exe'
  $New = Join-Path $InstallDir 'tok.new.exe'
  $Old = Join-Path $InstallDir "tok.old-$PID.exe"

  # A tok.exe that is already there stays until the new one is complete and runs. Windows can
  # rename a program that is running, but not overwrite it.
  New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
  try {
    Write-Host "Downloading $Url ..."
    Invoke-WebRequest -UseBasicParsing -Uri $Url -OutFile $New
    $runs = try { & $New --version | Out-Null; $LASTEXITCODE -eq 0 } catch { $false }
    if (-not $runs) { throw 'The downloaded file does not run on this computer. Nothing was installed.' }
    if (Test-Path $Dest) { Move-Item -Force $Dest $Old }
    Move-Item -Force $New $Dest
  } finally {
    if (-not (Test-Path $Dest) -and (Test-Path $Old)) { Move-Item -Force $Old $Dest }
    Remove-Item -Force $New, (Join-Path $InstallDir 'tok.old-*.exe') -ErrorAction SilentlyContinue
  }

  # Add ~/.local/bin to the user PATH if it isn't already there. The registry holds the PATH as
  # it was written, with names such as %USERPROFILE% that must stay in it.
  $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
  $userPath = [string]$key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
  $folders = $userPath -split ';' | ForEach-Object { [Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') }
  if ($folders -notcontains $InstallDir) {
    $key.SetValue('Path', "$InstallDir;$userPath".TrimEnd(';'), 'ExpandString')
    # Setting any variable this way makes Windows tell the running programs to read the PATH again.
    [Environment]::SetEnvironmentVariable('TOK_PATH_CHANGED', '1', 'User')
    [Environment]::SetEnvironmentVariable('TOK_PATH_CHANGED', [NullString]::Value, 'User')
    Write-Host "Added $InstallDir to your PATH (open a new terminal for it to take effect)."
  }
  $key.Close()
  if (($env:Path -split ';') -notcontains $InstallDir) { $env:Path = "$InstallDir;$env:Path" }

  # Set tok up in the AI tools it finds.
  & $Dest init
  $ready = $LASTEXITCODE -eq 0
  Write-Host ''
  if ($ready) {
    Write-Host "tok installed to $Dest"
    Write-Host 'Restart your AI tool, then run:  tok doctor'
  } else {
    Write-Host "tok installed to $Dest, but it could not be set up everywhere, see above."
    Write-Host 'Correct that, then run:  tok init'
  }
}
