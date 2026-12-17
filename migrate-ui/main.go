// mcop-migrate-ui: หน้าเว็บ local กดรัน `go run . db <status|migrate|rollback|seed>` ของ mcop-service-*
// ด้วยโค้ดจาก origin/<branch> + ไฟล์ .env.<env> ของ repo นั้น
// โดยใช้ git worktree ชั่วคราว จึงไม่ switch branch หรือแตะไฟล์ที่กำลังแก้อยู่ (deploy ข้าม branch อยู่ใน deploy.go)
// แท็บงานทีมอยู่ใน monitor.go · แท็บ Jobs อยู่ใน ../job-monitor · แท็บ Report Cache อยู่ใน ../cache-report · หน้า / = ../tabs.html
//
//	go run .                 # root = ../.. , เปิด http://127.0.0.1:8765
//	go run . -root ~/x/Grit
package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	jobmonitor "job-monitor"
	mapreports "map-reports"
)

//go:embed index.html
var page []byte

var (
	root     = flag.String("root", "../..", "โฟลเดอร์ที่มี service repos")
	addr     = flag.String("addr", ":8765", "listen address (LAN เห็นแค่แท็บงานทีม)")
	envRe    = regexp.MustCompile(`^[a-z0-9]+$`)
	branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	cmds     = []string{"status", "migrate", "rollback", "seed"}
	sslEnvs  = []string{"sctp", "fscp"}                   // DB ที่บังคับ SSL
	keepEnv  = []string{"PATH", "HOME", "USER", "TMPDIR", // unix
		"SYSTEMROOT", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "TEMP", "TMP", "PATHEXT", "COMSPEC"} // windows
)

// sslOverride: ทุก branch ของ service hardcode sslmode=disable แต่ถ้ามี DATABASE_SQL__DSN จะใช้ค่านั้นแทน
// pgx เติม host/user/password จาก PG* ที่ godotenv โหลดให้ (${X} = ค่าจากบรรทัดก่อนหน้าในไฟล์ ไม่ต้อง escape password)
// ponytail: ผูกกับ godotenv + pgx ของ service เลิกใช้เมื่อ service อ่าน sslmode จาก env ได้เอง
const sslOverride = `
DATABASE_SQL__DSN='sslmode=require TimeZone=Asia/Bangkok'
PGHOST=${DATABASE_SQL__HOST}
PGPORT=${DATABASE_SQL__PORT}
PGDATABASE=${DATABASE_SQL__DATABASE}
PGUSER=${DATABASE_SQL__USERNAME}
PGPASSWORD=${DATABASE_SQL__PASSWORD}
`

// openURL: เปิด browser (เป็น var ให้ test ปิดได้)
var openURL = func(u string) error {
	if runtime.GOOS == "windows" {
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
	}
	return exec.Command("open", u).Start() // macOS
}

type repo struct {
	Name string   `json:"name"`
	Envs []string `json:"envs"`
	Seed bool     `json:"seed"` // มี database/seeders (event/member/noti ไม่มีคำสั่ง db seed)
}

// repos: โฟลเดอร์ใน root ที่เป็น git repo และมี database/migrations พร้อม env จากไฟล์ .env.<env>
func repos() []repo {
	out := []repo{}
	dirs, _ := os.ReadDir(*root)
	for _, d := range dirs {
		dir := filepath.Join(*root, d.Name())
		if !exists(filepath.Join(dir, ".git")) || !exists(filepath.Join(dir, "database", "migrations")) {
			continue
		}
		r := repo{Name: d.Name(), Envs: []string{}, Seed: exists(filepath.Join(dir, "database", "seeders"))}
		files, _ := filepath.Glob(filepath.Join(dir, ".env.*"))
		for _, f := range files {
			if e := strings.TrimPrefix(filepath.Base(f), ".env."); envRe.MatchString(e) && e != "example" {
				r.Envs = append(r.Envs, e)
			}
		}
		out = append(out, r)
	}
	return out
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func validBranch(b string) bool { return branchRe.MatchString(b) && !strings.Contains(b, "..") }

// cleanEnv: ส่งให้ service แค่ env ที่ go ต้องใช้ ค่า DB จึงมาจาก .env.<env> เท่านั้น
// (godotenv ไม่ทับค่าที่ export ไว้ใน shell เลยต้องตัดออก กันยิงผิด DB)
func cleanEnv() (env []string) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains(keepEnv, strings.ToUpper(k)) || strings.HasPrefix(k, "GO") { // windows ใช้ "Path"
			env = append(env, kv)
		}
	}
	return env
}

func migrate(out io.Writer, dir, env, branch, cmd string) error {
	sh := func(dir string, env []string, name string, args ...string) error {
		fmt.Fprintf(out, "\n$ %s %s\n", name, strings.Join(args, " "))
		c := exec.Command(name, args...)
		c.Dir, c.Env, c.Stdout, c.Stderr = dir, env, out, out
		return c.Run()
	}
	data, err := os.ReadFile(filepath.Join(dir, ".env."+env))
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "→ %s  .env.%s  origin/%s  db %s\n", filepath.Base(dir), env, branch, cmd)
	for l := range strings.SplitSeq(string(data), "\n") {
		if k, _, _ := strings.Cut(l, "="); k == "DATABASE_SQL__HOST" || k == "DATABASE_SQL__PORT" || k == "DATABASE_SQL__DATABASE" {
			fmt.Fprintln(out, "→", strings.TrimSpace(l))
		}
	}
	if slices.Contains(sslEnvs, env) {
		data = append(data, sslOverride...)
		fmt.Fprintln(out, "→ sslmode=require")
	}
	tmp, err := os.MkdirTemp("", "mcop-migrate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := sh(dir, nil, "git", "fetch", "origin", branch); err != nil {
		return err
	}
	if err := sh(dir, nil, "git", "worktree", "add", "--detach", tmp, "origin/"+branch); err != nil {
		return err
	}
	defer sh(dir, nil, "git", "worktree", "remove", "--force", tmp)
	if err := os.WriteFile(filepath.Join(tmp, ".env"), data, 0o600); err != nil {
		return err
	}
	args := []string{"run", ".", "db", cmd}
	// seed ใช้ชุดตาม env (เช่น db seed sctp) เมื่อ branch นั้นมีไฟล์ *_<env>_data.sql ไม่งั้นใช้ไฟล์กลาง
	// (meeting/storage ไม่รับชื่อชุด และไม่มีไฟล์ชุด จึงไม่โดนส่งไป)
	if m, _ := filepath.Glob(filepath.Join(tmp, "database", "seeders", "*_"+env+"_data.sql")); cmd == "seed" && len(m) > 0 {
		args = append(args, env)
	}
	return sh(tmp, cleanEnv(), "go", args...)
}

// flusher: stream log ไปที่ browser และไม่คืน error ตอนปิดแท็บ
// ไม่งั้น pipe ปิดแล้ว service โดน SIGPIPE ตายกลาง migration
type flusher struct{ w http.ResponseWriter }

func (f *flusher) Write(p []byte) (int, error) {
	f.w.Write(p)
	http.NewResponseController(f.w).Flush()
	return len(p), nil
}

func run(w http.ResponseWriter, r *http.Request) {
	var req struct{ Repo, Env, Branch, Cmd string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	list := repos()
	i := slices.IndexFunc(list, func(x repo) bool { return x.Name == req.Repo })
	if i < 0 || !slices.Contains(list[i].Envs, req.Env) || !slices.Contains(cmds, req.Cmd) || !validBranch(req.Branch) ||
		req.Cmd == "seed" && !list[i].Seed {
		http.Error(w, "repo/env/branch/cmd ไม่ถูกต้อง", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	out := io.MultiWriter(os.Stdout, &flusher{w}) // terminal เก็บ log ไว้ด้วยเผื่อปิดแท็บ
	if err := migrate(out, filepath.Join(*root, req.Repo), req.Env, req.Branch, req.Cmd); err != nil {
		fmt.Fprintf(out, "\n✘ %v\n", err)
		return
	}
	fmt.Fprintln(out, "\n✔ จบ  (คำสั่ง db ของ service คืน exit 0 แม้ error ให้ดู log ด้านบนด้วย)")
}

// handler: migrate/deploy ใช้ได้เฉพาะเครื่องนี้ที่เปิดผ่าน 127.0.0.1/localhost
// (RemoteAddr กันเครื่องอื่นใน LAN, Host กัน DNS rebinding) ที่เหลือเห็นแค่ /monitor/
func handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, "../tabs.html")
	})
	mux.HandleFunc("GET /migrate", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /api/repos", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(repos()) })
	mux.HandleFunc("GET /report", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(reportPage)
	})
	mux.Handle("/map/", mapreports.Handler("../map-reports")) // แท็บ Map Reports UI อยู่ใน ../map-reports (Sync สั่ง Claude อ่าน repo FE)
	mux.HandleFunc("GET /api/report", reportData)
	mux.HandleFunc("GET /api/report/task", reportTask)
	mux.HandleFunc("POST /api/report/icon", setReportIcon) // เขียนไฟล์ใน mcop-api-spec · อยู่หลังด่านเฉพาะเครื่องนี้ + CrossOriginProtection
	mux.HandleFunc("POST /api/run", run)
	mux.HandleFunc("POST /api/deploy", deploy)
	mux.HandleFunc("POST /api/drift", driftHandler) // POST: ให้ CrossOriginProtection กันเว็บอื่นสั่ง fetch
	mux.Handle("/jobs/", jobmonitor.Handler(*root)) // แท็บ Jobs อยู่ใน ../job-monitor (ใช้ password DB จริง จึงอยู่หลังด่านเฉพาะเครื่องนี้)
	cache := http.StripPrefix("/cache", http.FileServer(http.Dir("../cache-report"))) // แท็บ Report Cache: เพิ่ม service = เพิ่ม object ใน ../cache-report/data.json
	mux.HandleFunc("GET /cache/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		cache.ServeHTTP(w, r)
	})
	files := http.StripPrefix("/monitor", http.FileServer(http.Dir(filepath.Join(monitorDir, "public"))))
	mux.HandleFunc("GET /monitor/", func(w http.ResponseWriter, r *http.Request) {
		// มี Last-Modified แต่ไม่มี Cache-Control = เบราว์เซอร์เดาเก็บ cache เอง iframe เลยค้างหน้าเก่าหลังแก้ไฟล์ · no-cache = เช็กทุกครั้ง (ไม่เปลี่ยนได้ 304)
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("POST /monitor/sync", syncHandler)
	mux.HandleFunc("POST /monitor/env", envHandler)
	h := http.NewCrossOriginProtection().Handler(mux) // กันเว็บอื่นยิง POST มาที่เครื่องนี้
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		host, _, _ := net.SplitHostPort(r.Host)
		local := net.ParseIP(ip).IsLoopback() && (host == "127.0.0.1" || host == "localhost")
		if !local && !strings.HasPrefix(r.URL.Path, "/monitor/") { // path มี .. ไม่หลุด: mux redirect ไป path สะอาดแล้วเข้าด่านนี้ใหม่
			http.Redirect(w, r, "/monitor/", http.StatusFound)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func main() {
	flag.Parse()
	*root, _ = filepath.Abs(*root)
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		for {
			pull()
			time.Sleep(time.Minute)
		}
	}()
	_, port, _ := net.SplitHostPort(*addr)
	url := "http://127.0.0.1:" + port
	log.Printf("root=%s  →  %s", *root, url)
	openURL(url)
	log.Fatal(http.Serve(ln, handler()))
}
