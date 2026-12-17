#!/usr/bin/env bash
# ./run.sh                    # root = .. (โฟลเดอร์แม่ของ mcop-tools), เปิด http://127.0.0.1:8765 (เครื่องอื่นใน LAN เปิด http://<ip เครื่องนี้>:8765 เห็นแค่แท็บงานทีม)
# ./run.sh -root ~/x/Grit     # ส่ง flag ต่อให้ main.go
set -euo pipefail
cd "$(dirname "$0")/migrate-ui" # path ใน main.go (../tabs.html, ../workload-monitor, ../job-monitor, ../cache-report, -root) นับจาก migrate-ui
exec go run . "$@"
