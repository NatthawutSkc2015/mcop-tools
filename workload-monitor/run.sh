#!/bin/bash
# Serve the dashboard to the LAN on :8765. server.py pulls the API-tasks tab every 60s and when someone presses sync. Ctrl+C stops it.
cd "$(dirname "$0")"
echo "Open: http://$(ipconfig getifaddr en0 || ipconfig getifaddr en1):8765/"
exec python3 -I server.py
