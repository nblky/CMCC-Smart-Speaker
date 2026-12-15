@echo off
setlocal
chcp 65001 >nul
set "arch=%PROCESSOR_ARCHITECTURE%"
if defined PROCESSOR_ARCHITEW6432 set "arch=%PROCESSOR_ARCHITEW6432%"
if /i "%arch%"=="amd64" goto run
if /i "%arch%"=="arm64" goto run
echo This package requires Windows x64 or ARM64.
pause
exit /b 1
:run
"%~dp0%arch%\cmcc-ecm.exe"
set "status=%errorlevel%"
if not "%status%"=="0" pause
exit /b %status%
