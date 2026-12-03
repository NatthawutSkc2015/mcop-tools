@echo off
rem run.bat                      root = ../.. , opens http://127.0.0.1:7788
rem run.bat -root C:\x\Grit      flags are passed to main.go
rem pushd, not cd /d: cd fails on network/shared folders like \\Mac\Home\...
pushd "%~dp0" || goto end
go run . %*
:end
rem always wait, so the error stays readable when double-clicked
pause
