@echo off
rem ============================================================
rem  webMine stop launcher (double-click to stop)
rem  Calls webmine.ps1 with the "stop" action.
rem  All Chinese messages come from webmine.ps1 (UTF-8 BOM).
rem ============================================================

setlocal
set "ROOT=%~dp0.."
set "PS1=%ROOT%\scripts\webmine.ps1"

powershell -NoProfile -ExecutionPolicy Bypass -File "%PS1%" stop

rem Keep window open so user can read the result
echo.
pause
