@echo off
setlocal
set "arch=%PROCESSOR_ARCHITECTURE%"
if defined PROCESSOR_ARCHITEW6432 set "arch=%PROCESSOR_ARCHITEW6432%"
if /I "%arch%"=="AMD64" goto run
if /I "%arch%"=="ARM64" goto run
echo This tool requires 64-bit Windows 11 on x64 or ARM64.
pause
exit /b 1

:run
"%~dp0runtime\%arch%\python.exe" -X utf8 "%~dp0flash.py" %*
set "result=%errorlevel%"
if "%~1"=="" pause
exit /b %result%
