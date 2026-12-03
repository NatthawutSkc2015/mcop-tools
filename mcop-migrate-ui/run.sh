#!/usr/bin/env bash
# ./run.sh                    # root = ../.. , เปิด http://127.0.0.1:7788
# ./run.sh -root ~/x/Grit     # ส่ง flag ต่อให้ main.go
set -euo pipefail
cd "$(dirname "$0")"
exec go run . "$@"
