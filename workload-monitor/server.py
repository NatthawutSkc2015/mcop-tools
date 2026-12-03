# Serve public/ to the LAN on :8765, pull the sheet every 60s and on POST /sync (the page's sync button).
import http.server, json, os, re, subprocess, sys, threading, time

HERE = os.path.dirname(os.path.abspath(__file__))
# Deploy tags ticked on the page: {"KC1234": ["dev", "stg"]}. Lives only here, never in the sheet.
# ponytail: anyone on the LAN can tick, no login or history; add both if a wrong tick ever matters.
ENVS = ("dev", "stg", "uat", "mig", "main")
ENV_FILE = os.path.join(HERE, "public", "envs.json")
TASK_ID = re.compile(r"[A-Z]{1,5}\d{1,8}")
env_lock = threading.Lock()
COOLDOWN = 10  # ponytail: anyone on the LAN can press sync; skip pulls <10s apart so clicks can't hammer Google
lock = threading.Lock()
last_ok = -COOLDOWN


def pull():
    """Run build.py once; returns (ok, status line). Serialised so the loop and the button never write data.json together."""
    global last_ok
    with lock:
        if time.monotonic() - last_ok < COOLDOWN:
            return True, "RECENT"
        try:
            r = subprocess.run([sys.executable, "-I", os.path.join(HERE, "build.py")],
                               capture_output=True, text=True, timeout=60)
            lines = (r.stdout + r.stderr).strip().splitlines()
            ok, msg = r.returncode == 0, (lines[-1] if lines else "no output")
        except subprocess.TimeoutExpired:
            ok, msg = False, "timeout after 60s"
        if ok:
            last_ok = time.monotonic()
        print(msg if ok else f"pull failed: {msg}", flush=True)
        return ok, msg


def set_env(tid, env, on):
    """Tick/untick one tag; returns the whole map. A corrupt file raises instead of being overwritten with {}."""
    with env_lock:
        try:
            data = json.load(open(ENV_FILE, encoding="utf-8"))
        except FileNotFoundError:
            data = {}
        cur = set(data.get(tid, [])) | {env} if on else set(data.get(tid, [])) - {env}
        if cur:
            data[tid] = [e for e in ENVS if e in cur]
        else:
            data.pop(tid, None)
        text = json.dumps(data, ensure_ascii=False, sort_keys=True)
        open(ENV_FILE + ".tmp", "w", encoding="utf-8").write(text)
        os.replace(ENV_FILE + ".tmp", ENV_FILE)
        return text


def loop():
    while True:
        pull()
        time.sleep(60)


class Handler(http.server.SimpleHTTPRequestHandler):
    def __init__(self, *a, **kw):
        super().__init__(*a, directory=os.path.join(HERE, "public"), **kw)

    def reply(self, code, text, ctype="text/plain"):
        body = text.encode()
        self.send_response(code)
        self.send_header("Content-Type", ctype + "; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        if self.path == "/sync":
            ok, msg = pull()
            return self.reply(200 if ok else 502, msg)
        if self.path != "/env":
            return self.send_error(404)
        try:  # body: {"id": "KC1234", "env": "stg", "on": true}
            req = json.loads(self.rfile.read(min(int(self.headers.get("Content-Length") or 0), 1000)))
            tid, env, on = req["id"], req["env"], req["on"]
        except (ValueError, KeyError, TypeError):
            return self.send_error(400)
        if not (isinstance(tid, str) and TASK_ID.fullmatch(tid) and env in ENVS and isinstance(on, bool)):
            return self.send_error(400)
        self.reply(200, set_env(tid, env, on), "application/json")


threading.Thread(target=loop, daemon=True).start()
http.server.ThreadingHTTPServer(("0.0.0.0", 8765), Handler).serve_forever()
