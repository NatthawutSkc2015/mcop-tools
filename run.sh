#!/usr/bin/env bash
# ./run.sh                    # root = .. (โฟลเดอร์แม่ของ mcop-tools), เปิด http://127.0.0.1:8765 (เครื่องอื่นใน LAN เปิด http://<ip เครื่องนี้>:8765 เห็นแค่แท็บงานทีม)
# ./run.sh -root ~/x/Grit     # ส่ง flag ต่อให้ main.go
set -euo pipefail
cd "$(dirname "$0")/migrate-ui" # path ใน main.go (../tabs.html, ../workload-monitor, ../job-monitor, ../cache-report, -root) นับจาก migrate-ui
# build ไว้ path เดิม (go run ได้ path ใหม่ทุกครั้งที่โค้ดเปลี่ยน) · binary เปลี่ยนเมื่อไหร่ macOS firewall บล็อก LAN จนกว่าจะ allow ใหม่ → ขอ sudo เฉพาะตอนนั้น
bin="$PWD/.bin/mcop-migrate-ui"
go build -o "$bin" .
fw=/usr/libexec/ApplicationFirewall/socketfilterfw
sum=$(shasum "$bin")
if [[ -x $fw && $("$fw" --getglobalstate) == *enabled* && $sum != "$(cat .bin/allowed 2>/dev/null)" ]]; then
  echo "binary ใหม่: allow ใน macOS firewall ให้เครื่องใน LAN เข้าได้ (ขอรหัส sudo)"
  { sudo "$fw" --remove "$bin" >/dev/null || true; sudo "$fw" --add "$bin" >/dev/null && sudo "$fw" --unblockapp "$bin" >/dev/null && echo "$sum" > .bin/allowed; } ||
    echo "⚠ allow firewall ไม่สำเร็จ: เครื่องอื่นใน LAN จะเข้าไม่ได้ (เปิดบนเครื่องนี้ได้ปกติ)"
fi
exec "$bin" "$@"
