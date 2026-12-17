package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReposAndBranch(t *testing.T) {
	*root = t.TempDir()
	svc := filepath.Join(*root, "mcop-service-x")
	os.MkdirAll(filepath.Join(svc, ".git"), 0o755)
	os.MkdirAll(filepath.Join(svc, "database", "migrations"), 0o755)
	os.MkdirAll(filepath.Join(svc, "database", "seeders"), 0o755)
	os.MkdirAll(filepath.Join(*root, "not-a-service"), 0o755)
	for _, f := range []string{".env", ".env.example", ".env.stg", ".env.sctp", ".env.staging.local.example"} {
		os.WriteFile(filepath.Join(svc, f), nil, 0o600)
	}
	if got := repos(); len(got) != 1 || !slices.Equal(got[0].Envs, []string{"sctp", "stg"}) || !got[0].Seed {
		t.Fatalf("repos() = %+v", got)
	}
	for b, ok := range map[string]bool{"develop": true, "specs/v0.3.2": true, "-x": false, "a b": false, "a/../b": false, "x;rm": false} {
		if validBranch(b) != ok {
			t.Errorf("validBranch(%q) != %v", b, ok)
		}
	}
}

// TestGate: เครื่องอื่นใน LAN / DNS rebinding เข้าได้แค่ /monitor/ · tag env บันทึกลงไฟล์เรียงตามลำดับ env
func TestGate(t *testing.T) {
	monitorDir = t.TempDir()
	os.MkdirAll(filepath.Join(monitorDir, "public"), 0o755)
	os.WriteFile(filepath.Join(monitorDir, "public", "data.json"), []byte(`{}`), 0o644)
	h := handler()
	do := func(method, target, remote, host, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.RemoteAddr, r.Host = remote, host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const me, lan = "127.0.0.1:5555", "192.168.1.9:5555"
	for _, c := range []struct {
		method, target, remote, host string
		code                         int
	}{
		{"GET", "/", me, "127.0.0.1:8765", 200},
		{"GET", "/api/repos", me, "localhost:8765", 200},
		{"GET", "/api/repos", lan, "192.168.1.5:8765", 302},
		{"POST", "/api/run", lan, "192.168.1.5:8765", 302},
		{"GET", "/api/repos", me, "evil.com:8765", 302},      // DNS rebinding
		{"GET", "/monitor/../api/repos", lan, "x:8765", 301}, // mux แค่ redirect ไป /api/repos ซึ่งโดนด่านอีกรอบ
		{"GET", "/monitor/data.json", lan, "192.168.1.5:8765", 200},
		{"GET", "/jobs/api/repos", lan, "192.168.1.5:8765", 302}, // jobs ใช้ password DB จริง เฉพาะเครื่องนี้
		{"GET", "/jobs/api/repos", me, "127.0.0.1:8765", 200},
		{"GET", "/map/data.json", me, "127.0.0.1:8765", 200},
		{"GET", "/map/", lan, "192.168.1.5:8765", 302},
		{"GET", "/cache/data.json", me, "127.0.0.1:8765", 200},
		{"GET", "/cache/", lan, "192.168.1.5:8765", 302},
	} {
		if w := do(c.method, c.target, c.remote, c.host, ""); w.Code != c.code {
			t.Errorf("%s %s from %s host %s = %d, want %d", c.method, c.target, c.remote, c.host, w.Code, c.code)
		}
	}
	env := func(body string) string {
		return strings.TrimSpace(do("POST", "/monitor/env", lan, "192.168.1.5:8765", body).Body.String())
	}
	env(`{"id":"KC1","env":"uat","on":true}`)
	if got := env(`{"id":"KC1","env":"dev","on":true}`); got != `{"KC1":["dev","uat"]}` {
		t.Errorf("env tick = %s", got)
	}
	if got := env(`{"id":"KC1","env":"dev","on":false}`); got != `{"KC1":["uat"]}` {
		t.Errorf("env untick = %s", got)
	}
	if w := do("POST", "/monitor/env", lan, "192.168.1.5:8765", `{"id":"../x","env":"dev","on":true}`); w.Code != 400 {
		t.Errorf("bad id = %d", w.Code)
	}
}

// TestReportIcon: เปลี่ยน icon = แก้ name: + rename ไฟล์ · icon แปลก / path หลุดออกนอก API Spec = 400
func TestReportIcon(t *testing.T) {
	*root = t.TempDir()
	dir := filepath.Join(specRoot(), "api-auth", "Account")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "🟡 🚑 list.bru"), []byte("meta {\r\n  name: 🟡 🚑 list\r\n  seq: 1\r\n}\r\n"), 0o644)
	h := handler()
	post := func(body string) int {
		r := httptest.NewRequest("POST", "/api/report/icon", strings.NewReader(body))
		r.RemoteAddr, r.Host = "127.0.0.1:5555", "127.0.0.1:8765"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := post(`{"file":"api-auth/Account/🟡 🚑 list.bru","icon":"♻️"}`); c != 200 {
		t.Fatalf("set icon = %d", c)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "♻️ list.bru")); err != nil || string(b) != "meta {\r\n  name: ♻️ list\r\n  seq: 1\r\n}\r\n" {
		t.Fatalf("after set = %q, %v", b, err)
	}
	if c := post(`{"file":"api-auth/Account/♻️ list.bru","icon":""}`); c != 200 {
		t.Fatalf("remove icon = %d", c)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "list.bru")); !strings.Contains(string(b), "  name: list\r\n") {
		t.Fatalf("after remove = %q", b)
	}
	for _, body := range []string{`{"file":"api-auth/Account/list.bru","icon":"🍕"}`, `{"file":"../x.bru","icon":"🔷"}`, `{"file":"/etc/x.bru","icon":"🔷"}`} {
		if c := post(body); c != 400 {
			t.Errorf("%s = %d, want 400", body, c)
		}
	}
}

// TestReportFromGit: report อ่านจาก branch หลักของ remote (ไม่ใช่ working tree) · จัดกลุ่ม icon + domain + dir
func TestReportFromGit(t *testing.T) {
	src := t.TempDir()
	dir := filepath.Join(src, "bruno", "API Spec", "api-auth", "sarabun")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "🟡 list.bru"), []byte("meta {\n  name: 🟡 list\n}\nget {\n  url: {{URL}}/api/v1/x\n}\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "folder.bru"), []byte("meta {\n  name: 🟡 folder\n}\n"), 0o644)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", src}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	os.WriteFile(filepath.Join(dir, "♻️ uncommitted.bru"), []byte("meta {\n  name: ♻️ uncommitted\n}\n"), 0o644)
	specURL, specGit = src, filepath.Join(t.TempDir(), "cache.git")
	b, err := specTar()
	if err != nil {
		t.Fatal(err)
	}
	groups, err := scanReport(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	it := groups[0].Items
	if groups[0].Icon != "🟡" || len(it) != 1 || it[0] != (reportItem{"GET", "{{URL}}/api/v1/x", "🟡 list", "list", "api-auth/sarabun/🟡 list.bru", "api-auth > sarabun", "Sarabun"}) {
		t.Fatalf("🟡 = %+v", groups[0])
	}
	if groups[3].Count != 0 {
		t.Fatalf("uncommitted file counted: %+v", groups[3])
	}
}

// TestReportTask: SA แก้ spec ก่อน แล้วค่อยเปลี่ยน icon เป็น 🚑 → ต้องเทียบกับเวอร์ชัน ♻️ (ตาม rename) · cache เดิมที่ shallow ต้อง unshallow ได้
func TestReportTask(t *testing.T) {
	src := t.TempDir()
	dir := filepath.Join(src, "bruno", "API Spec", "api-auth", "Finance")
	os.MkdirAll(dir, 0o755)
	git := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", src, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write := func(name, body string) { os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644) }
	spec := func(icon, field string) string {
		return "meta {\n  name: " + icon + "pay\n}\n\npost {\n  url: {{URL}}/api/v1/pay\n}\n\nbody:json {\n  {\n    \"" + field + "\": 1,\n    \"remark\": \"\",\n    \"note\": \"\"\n  }\n}\n"
	}
	write("♻️ pay.bru", spec("♻️ ", "amount"))
	write("new.bru", "meta {\n  name: 🚑 new\n}\n")
	git("init", "-q")
	git("add", ".")
	git("commit", "-qm", "BE done")
	write("♻️ pay.bru", spec("♻️ ", "loan_amount"))
	git("commit", "-qam", "SA edit")
	git("mv", filepath.Join(dir, "♻️ pay.bru"), filepath.Join(dir, "🚑 pay.bru"))
	write("🚑 pay.bru", spec("🚑 ", "loan_amount"))
	git("commit", "-qam", "icon 🚑")

	specURL, specGit = src, filepath.Join(t.TempDir(), "cache.git")
	os.MkdirAll(specGit, 0o755)
	exec.Command("git", "-C", specGit, "init", "-q", "--bare").Run()
	exec.Command("git", "-C", specGit, "fetch", "-q", "--depth=1", "file://"+src, "HEAD").Run() // cache แบบเดิม
	if _, err := specTar(); err != nil {
		t.Fatal(err)
	}
	var sent string
	summarize = func(_ context.Context, input string) ([]string, error) { sent = input; return []string{"ข้อ 1"}, nil }
	get := func(file string) string {
		rec := httptest.NewRecorder()
		reportTask(rec, httptest.NewRequest("GET", "/api/report/task?file="+url.QueryEscape(file), nil))
		return strings.TrimSpace(rec.Body.String())
	}
	if got := get("api-auth/Finance/🚑 pay.bru"); got != `{"changes":["ข้อ 1"]}` ||
		!strings.Contains(sent, `-    "amount": 1,`) || !strings.Contains(sent, `+    "loan_amount": 1,`) {
		t.Fatalf("got %s · sent %s", got, sent)
	}
	if get("api-auth/Finance/new.bru"); !strings.Contains(sent, "ยังไม่เคย") || !strings.Contains(sent, "name: 🚑 new") {
		t.Fatalf("new file sent %s", sent)
	}
}

func TestPythonCandidates(t *testing.T) {
	if got := pythonCandidates("windows"); !slices.Equal(got[0], []string{"py", "-3"}) || !slices.Equal(got[1], []string{"python"}) || !slices.Equal(got[2], []string{"python3"}) {
		t.Fatalf("Windows Python candidates = %v", got)
	}
	if got := pythonCandidates("darwin"); len(got) != 2 || !slices.Equal(got[0], []string{"python3"}) {
		t.Fatalf("macOS Python candidates = %v", got)
	}
}

func TestCleanEnv(t *testing.T) {
	t.Setenv("Path", `C:\Go\bin`)
	t.Setenv("DATABASE_SQL__HOST", "prod-db")
	if env := cleanEnv(); !slices.Contains(env, `Path=C:\Go\bin`) || slices.Contains(env, "DATABASE_SQL__HOST=prod-db") {
		t.Fatalf("cleanEnv() = %v", env)
	}
}
