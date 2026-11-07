@echo off
rem ============================================================
rem  webMine quick launcher (double-click to start)
rem  Usage:  start.bat [start|stop|restart|status]
rem  Default action is "start" when no argument given.
rem  All Chinese messages come from webmine.ps1 (UTF-8 BOM).
rem ============================================================

setlocal
set "ROOT=%~dp0.."
set "PS1=%ROOT%\scripts\webmine.ps1"

if "%~1"=="" (
    powershell -NoProfile -ExecutionPolicy Bypass -File "%PS1%" start
) else (
    powershell -NoProfile -ExecutionPolicy Bypass -File "%PS1%" %~1
)

rem Keep window open so user can read the result
echo.
pause
