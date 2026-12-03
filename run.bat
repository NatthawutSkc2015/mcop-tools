@echo off
rem run.bat                      root = .. (parent of mcop-tools), opens http://127.0.0.1:8765 (other LAN machines: http://<this ip>:8765, team tab only)
rem run.bat -root C:\x\Grit      flags are passed to main.go
rem pushd, not cd /d: cd fails on network/shared folders like \\Mac\Home\...
rem runs from migrate-ui: paths in main.go (..\tabs.html, ..\workload-monitor, ..\job-monitor, -root) are relative to it
pushd "%~dp0migrate-ui" || goto end
go run . %*
:end
rem always wait, so the error stays readable when double-clicked
pause
