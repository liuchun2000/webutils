@echo off
:: webutils installer for Windows (amd64 / arm64)
::
:: Downloads the matching release zip from GitHub Releases, verifies its SHA-256,
:: installs webutils.exe into the user profile and appends that directory to the
:: user PATH. No administrator rights are required.
::
:: Messages and comments stay ASCII on purpose: cmd.exe reads .bat files in the
:: active code page, so non-ASCII text would break on some systems.
::
:: Usage:
::   install.bat              install the latest release
::   install.bat v0.1.0       install a specific version (leading v is optional)
:: Environment:
::   WEBUTILS_VERSION         default version (argument overrides it)
::   WEBUTILS_INSTALL_DIR     override the install directory
::                            (default: %LOCALAPPDATA%\Programs\webutils)

setlocal EnableExtensions EnableDelayedExpansion

if /i "%~1"=="-h" goto :usage
if /i "%~1"=="--help" goto :usage
if "%~1"=="/?" goto :usage

set "REPO=liuchun2000/webutils"
set "VERSION=%~1"
if not defined VERSION set "VERSION=%WEBUTILS_VERSION%"

:: PROCESSOR_ARCHITEW6432 is set when a 32-bit cmd runs on 64-bit Windows
set "ARCH="
if /i "%PROCESSOR_ARCHITEW6432%"=="AMD64" set "ARCH=amd64"
if /i "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "ARCH=arm64"
if not defined ARCH if /i "%PROCESSOR_ARCHITECTURE%"=="AMD64" set "ARCH=amd64"
if not defined ARCH if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "ARCH=arm64"
if not defined ARCH (
  echo [webutils] Unsupported CPU architecture: %PROCESSOR_ARCHITECTURE% ^(only amd64 / arm64^)
  exit /b 1
)

where powershell >nul 2>nul
if errorlevel 1 (
  echo [webutils] Windows PowerShell is required but was not found
  exit /b 1
)

:: Resolve the release tag; query the GitHub API when no version was given
set "TAG="
if defined VERSION (
  set "TAG=v!VERSION:v=!"
) else (
  for /f "usebackq delims=" %%i in (`powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; [Net.ServicePointManager]::SecurityProtocol=[Net.SecurityProtocolType]::Tls12; (Invoke-RestMethod -UseBasicParsing -Headers @{'User-Agent'='webutils-install'} -Uri 'https://api.github.com/repos/%REPO%/releases/latest').tag_name"`) do set "TAG=%%i"
)
if not defined TAG (
  echo [webutils] Failed to resolve the latest version.
  echo [webutils] Specify one explicitly, e.g. install.bat v0.1.0
  exit /b 1
)
set "NUM=!TAG:v=!"
set "ASSET=webutils_!NUM!_windows_%ARCH%.zip"
set "BASE_URL=https://github.com/%REPO%/releases/download/!TAG!"

set "WORK=%TEMP%\webutils-install-%RANDOM%%RANDOM%"
mkdir "%WORK%" 2>nul
if errorlevel 1 (
  echo [webutils] Failed to create temp directory: %WORK%
  exit /b 1
)

set "DOWNLOAD=%WORK%\%ASSET%"
set "CHECKSUMS=%WORK%\checksums.txt"

echo [webutils] Downloading !TAG! ^(!ASSET!^) ...
set "WB_URL=%BASE_URL%/%ASSET%"
set "WB_OUT=%DOWNLOAD%"
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; [Net.ServicePointManager]::SecurityProtocol=[Net.SecurityProtocolType]::Tls12; Invoke-WebRequest -UseBasicParsing -Uri $env:WB_URL -OutFile $env:WB_OUT"
if errorlevel 1 (
  echo [webutils] Download failed: %BASE_URL%/%ASSET%
  goto :fail
)

set "WB_URL=%BASE_URL%/checksums.txt"
set "WB_OUT=%CHECKSUMS%"
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; [Net.ServicePointManager]::SecurityProtocol=[Net.SecurityProtocolType]::Tls12; Invoke-WebRequest -UseBasicParsing -Uri $env:WB_URL -OutFile $env:WB_OUT"
if errorlevel 1 (
  echo [webutils] Failed to download checksums.txt, cannot verify the archive, aborting.
  goto :fail
)

:: Fail closed: missing entry (exit 2) and hash mismatch (exit 1) both abort the install
echo [webutils] Verifying SHA-256 ...
set "WB_FILE=%DOWNLOAD%"
set "WB_SUMS=%CHECKSUMS%"
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $h=(Get-FileHash -Algorithm SHA256 -LiteralPath $env:WB_FILE).Hash.ToLower(); $name=Split-Path -Leaf $env:WB_FILE; $want=''; foreach($l in Get-Content -LiteralPath $env:WB_SUMS){ $p=$l -split '\s+',2; if($p.Count -eq 2 -and $p[1].Trim() -eq $name){ $want=$p[0].ToLower() } }; if(-not $want){ exit 2 }; if($want -ne $h){ exit 1 }"
if errorlevel 2 (
  echo [webutils] checksums.txt has no entry for !ASSET!, cannot verify the archive, aborting.
  goto :fail
)
if errorlevel 1 (
  echo [webutils] SHA-256 mismatch: the downloaded file may be corrupted or tampered with, aborting.
  goto :fail
)

:extract
set "WB_FILE=%DOWNLOAD%"
set "WB_DIR=%WORK%\extract"
mkdir "%WB_DIR%" 2>nul
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; Expand-Archive -LiteralPath $env:WB_FILE -DestinationPath $env:WB_DIR -Force"
if errorlevel 1 (
  echo [webutils] Failed to extract %DOWNLOAD%
  goto :fail
)
if not exist "%WB_DIR%\webutils.exe" (
  echo [webutils] webutils.exe is missing from the archive
  goto :fail
)

set "INSTALL_DIR=%WEBUTILS_INSTALL_DIR%"
if not defined INSTALL_DIR set "INSTALL_DIR=%LOCALAPPDATA%\Programs\webutils"
if not exist "%INSTALL_DIR%" mkdir "%INSTALL_DIR%"
if errorlevel 1 (
  echo [webutils] Failed to create install directory: %INSTALL_DIR%
  goto :fail
)
copy /Y "%WB_DIR%\webutils.exe" "%INSTALL_DIR%\webutils.exe" >nul
if errorlevel 1 (
  echo [webutils] Failed to copy webutils.exe to %INSTALL_DIR%
  goto :fail
)

:: Add the install directory to the user PATH once; SetEnvironmentVariable avoids
:: the 1024-character truncation that setx applies to PATH
set "WB_DIR=%INSTALL_DIR%"
powershell -NoProfile -ExecutionPolicy Bypass -Command "$d=$env:WB_DIR; $p=[Environment]::GetEnvironmentVariable('Path','User'); $parts=@(); if($p){ $parts=@($p -split ';' | Where-Object { $_ }) }; if($parts -notcontains $d){ [Environment]::SetEnvironmentVariable('Path', (($parts + $d) -join ';'), 'User') }"
if errorlevel 1 echo [webutils] Warning: could not add %INSTALL_DIR% to the user PATH, add it manually.

rmdir /S /Q "%WORK%" >nul 2>nul
echo [webutils] Installed webutils !TAG! to %INSTALL_DIR%\webutils.exe
echo [webutils] Open a new terminal so the updated PATH takes effect, then run:
echo     webutils -open
echo [webutils] Or start it right away: "%INSTALL_DIR%\webutils.exe" -open
exit /b 0

:fail
echo [webutils] Installation failed. If webutils is running, stop it and try again.
rmdir /S /Q "%WORK%" >nul 2>nul
exit /b 1

:usage
echo Usage: install.bat [version]
echo   version   release tag to install, e.g. v0.1.0 (default: latest release)
echo Environment:
echo   WEBUTILS_VERSION       default version ^(argument overrides it^)
echo   WEBUTILS_INSTALL_DIR   install directory (default: %%LOCALAPPDATA%%\Programs\webutils)
exit /b 0
