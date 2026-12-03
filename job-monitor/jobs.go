// Package jobmonitor: แท็บ Jobs ดูตาราง jobs ของ service ใน root ที่มี migration create_jobs_table (ตอนนี้มีแค่ finance)
// ต่อ DB ตรงด้วย DATABASE_SQL__* จาก .env.<env> ของ repo นั้น · หน้าตาโคลนจาก Jobs monitor ของ labs-go
// ไม่มีด่านในตัว: migrate-ui mount ไว้ที่ /jobs/ หลังด่านเฉพาะเครื่องนี้ + CrossOriginProtection (ใช้ password จริงของทุก env)
package jobmonitor

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

//go:embed index.html
var page []byte

// durationSQL = เวลาที่ใช้ตาม status (ตรงกับ dur() ใน index.html) processing นับถึงตอนนี้
const durationSQL = `CASE status WHEN 'completed' THEN completed_at WHEN 'failed' THEN failed_at WHEN 'processing' THEN now() END - processing_started_at`

// jobsWhere: ตัวกรองว่าง = ไม่กรอง · from/to = ISO ช่วง [from, to) บน created_at
const jobsWhere = `($1 = '' OR status::text = $1) AND ($2 = '' OR task = $2)
	AND ($3 = '' OR created_at >= NULLIF($3, '')::timestamptz) AND ($4 = '' OR created_at < NULLIF($4, '')::timestamptz)`

// ให้ Postgres ประกอบ JSON ให้เลย ชื่อ field = ชื่อ column ตรงกับที่หน้าเว็บใช้
// ponytail: count/group by ทั้งตารางทุก 5 วิ เหมือน labs-go ถ้าตาราง jobs ใหญ่จนช้าค่อยเพิ่ม index หรือ cache
const listSQL = `SELECT json_build_object(
	'jobs', (SELECT coalesce(json_agg(j), '[]') FROM (SELECT * FROM jobs WHERE ` + jobsWhere + ` ORDER BY {order} LIMIT 50 OFFSET $5) j),
	'total', (SELECT count(*) FROM jobs WHERE ` + jobsWhere + `),
	'counts', (SELECT coalesce(json_object_agg(status, n), '{}') FROM (SELECT status, count(*) n FROM jobs GROUP BY status) c),
	'tasks', (SELECT coalesce(json_agg(DISTINCT task ORDER BY task), '[]') FROM jobs))::text`

const workflowSQL = `SELECT coalesce(json_agg(j), '[]')::text FROM (SELECT * FROM jobs
	WHERE payload->>'workflow_id' = (SELECT payload->>'workflow_id' FROM jobs WHERE id = $1) ORDER BY created_at LIMIT 200) j`

var (
	envs    = []string{"dev", "stg", "uat", "mig", "sctp", "fscp"} // ไฟล์ .env.<env> (.env เฉยๆ ชี้ localhost ไม่ใช้)
	sslEnvs = []string{"sctp", "fscp"}                             // DB ที่บังคับ SSL (เหมือน migrate-ui)
	order   = map[string]string{                                   // whitelist: ไม่เอา string จาก browser ไปต่อ SQL
		"":     "created_at DESC, id DESC",
		"desc": durationSQL + " DESC NULLS LAST, created_at DESC, id DESC",
		"asc":  durationSQL + " ASC NULLS LAST, created_at DESC, id DESC",
	}
	// เหมือน labs-go: ไม่แตะ job ที่ processing · retry ปลุก worker ของ service ผ่าน channel jobs_available
	actions = map[string]string{
		"retry": `WITH u AS (UPDATE jobs SET status = 'pending', attempt_count = 0, exception = NULL, available_at = now()
			WHERE id = $1 AND status NOT IN ('pending', 'processing') RETURNING id) SELECT pg_notify('jobs_available', id::text) FROM u`,
		"delete": `DELETE FROM jobs WHERE id = $1 AND status <> 'processing'`,
	}
	poolMu sync.Mutex
	pools  = map[string]*pgxpool.Pool{} // cache ต่อไฟล์ .env.<env> · ponytail: อ่านไฟล์ครั้งเดียว แก้ .env แล้วต้อง restart
)

type repo struct {
	Name string   `json:"name"`
	Envs []string `json:"envs"`
}

// repos: repo ใน root ที่มีตาราง jobs พร้อม env ที่มีไฟล์ .env.<env>
func repos(root string) []repo {
	out := []repo{}
	files, _ := filepath.Glob(filepath.Join(root, "*", "database", "migrations", "*_create_jobs_table.up.sql"))
	for _, f := range files {
		dir := filepath.Dir(filepath.Dir(filepath.Dir(f)))
		if len(out) > 0 && out[len(out)-1].Name == filepath.Base(dir) {
			continue
		}
		r := repo{Name: filepath.Base(dir), Envs: []string{}}
		for _, e := range envs {
			if _, err := os.Stat(filepath.Join(dir, ".env."+e)); err == nil {
				r.Envs = append(r.Envs, e)
			}
		}
		out = append(out, r)
	}
	return out
}

// db: pool ของ DB ตามไฟล์ env · ค่าที่ไม่มีในไฟล์ใช้ default เดียวกับ config/database.go ของ service
func db(root, name, env string) (*pgxpool.Pool, error) {
	if !slices.ContainsFunc(repos(root), func(r repo) bool { return r.Name == name && slices.Contains(r.Envs, env) }) {
		return nil, errors.New("repo/env ไม่ถูกต้อง")
	}
	poolMu.Lock()
	defer poolMu.Unlock()
	key := filepath.Join(root, name, ".env."+env)
	if p := pools[key]; p != nil {
		return p, nil
	}
	v, err := godotenv.Read(key) // อ่านแบบเดียวกับ service (quote, ${X})
	if err != nil {
		return nil, err
	}
	get := func(k, def string) string { return cmp.Or(v["DATABASE_SQL__"+k], def) }
	ssl := "disable"
	if slices.Contains(sslEnvs, env) {
		ssl = "require"
	}
	u := url.URL{ // host อยู่ใน URL ให้ pgx สร้าง TLS ให้ host นี้
		Scheme: "postgres", User: url.UserPassword(get("USERNAME", "postgres"), v["DATABASE_SQL__PASSWORD"]),
		Host: net.JoinHostPort(get("HOST", "127.0.0.1"), get("PORT", "5432")), Path: "/" + get("DATABASE", "postgres"),
		// min_conns=1: เลือก env ไหนแล้วค้าง connection ไว้ 1 เส้นตลอด สลับกลับมาไม่ต้องต่อใหม่ (pool ต่อให้เองถ้าหลุด)
		RawQuery: "sslmode=" + ssl + "&connect_timeout=10&pool_max_conns=2&pool_min_conns=1",
	}
	p, err := pgxpool.New(context.Background(), u.String()) // ไม่รอต่อ: pool ต่อ connection แรกใน background
	if err != nil {
		return nil, err
	}
	pools[key] = p
	return p, nil
}

// Handler: หน้า /jobs/ + api ใต้ /jobs/api/ ของ repo ใน root
func Handler(root string) http.Handler {
	// query: รัน SQL ที่คืน JSON ก้อนเดียวแล้วส่งต่อให้หน้าเว็บตรงๆ
	query := func(w http.ResponseWriter, r *http.Request, sql string, args ...any) {
		p, err := db(root, r.FormValue("repo"), r.FormValue("env"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		var out string
		if err := p.QueryRow(ctx, sql, args...).Scan(&out); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, out)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /jobs/{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /jobs/api/repos", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(repos(root)) })
	// GET /jobs/api/list?repo=&env=&status=&task=&from=&to=&sort=&page=
	mux.HandleFunc("GET /jobs/api/list", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		o, ok := order[q.Get("sort")]
		n, err := strconv.Atoi(cmp.Or(q.Get("page"), "0"))
		if !ok || err != nil || n < 0 {
			http.Error(w, "sort/page ไม่ถูกต้อง", http.StatusBadRequest)
			return
		}
		query(w, r, strings.Replace(listSQL, "{order}", o, 1), q.Get("status"), q.Get("task"), q.Get("from"), q.Get("to"), n*50)
	})
	// GET /jobs/api/workflow?repo=&env=&id=
	mux.HandleFunc("GET /jobs/api/workflow", func(w http.ResponseWriter, r *http.Request) { query(w, r, workflowSQL, r.FormValue("id")) })
	// POST /jobs/api/{retry|delete} {"repo", "env", "id"}
	mux.HandleFunc("POST /jobs/api/{action}", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Repo, Env, ID string }
		sql, ok := actions[r.PathValue("action")]
		if !ok || json.NewDecoder(io.LimitReader(r.Body, 1000)).Decode(&req) != nil {
			http.Error(w, "ต้องเป็น {repo, env, id}", http.StatusBadRequest)
			return
		}
		p, err := db(root, req.Repo, req.Env)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		tag, err := p.Exec(ctx, sql, req.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if tag.RowsAffected() == 0 {
			http.Error(w, "ไม่พบ job หรือ job กำลังทำงาน/อยู่ในคิวอยู่แล้ว", http.StatusConflict)
			return
		}
		io.WriteString(w, "ok")
	})
	return mux
}
