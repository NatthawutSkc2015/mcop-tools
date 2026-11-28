package main

// deploy: เลื่อนโค้ดข้าม branch ตาม flow ของทีม ทำกับ origin ผ่าน worktree ชั่วคราว ไม่แตะ branch ที่ checkout อยู่
//
//	dev      merge db-migration + develop เข้า db-migrations-dev, push แล้วเปิดหน้า PR → develop
//	stg      rebase specs/{v} บน develop แล้ว push --force-with-lease
//	uat/mig  สร้าง uat/{v} หรือ mig/{v} จาก specs/{v} (มีอยู่แล้ว = หยุด)
//	main     เปิดหน้า PR uat/{v} → main
//
// กดครั้งแรก (Plan ว่าง) = fetch แล้วคืนแผนให้ดู, กดยืนยัน = fetch ใหม่ แผนต้องตรงกับที่เห็นทุกตัวอักษรถึงจะลงมือ

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	steps = []string{"dev", "stg", "uat", "mig", "main"}
	verRe = regexp.MustCompile(`^[A-Za-z0-9]+([.-][A-Za-z0-9]+)*$`) // v0.3.2 · ไม่มี / หรือ ..
	ghRe  = regexp.MustCompile(`github\.com[:/](.+?)(?:\.git)?/?$`)
)

type gitFn func(dir string, args ...string) error

// upToDate: โค้ดเท่ากันแล้ว ไม่มีอะไรต้อง deploy (ไม่ใช่ error) หน้าเว็บโชว์ว่าอัปเดตล่าสุดแล้ว
type upToDate string

func (u upToDate) Error() string { return string(u) }

// git: รัน git เงียบ ๆ คืน output · ห้ามถาม password ใน terminal ไม่งั้น request ค้าง
func git(dir string, args ...string) (string, error) {
	c := exec.Command("git", args...)
	c.Dir, c.Env = dir, append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	b, err := c.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %v\n%s", strings.Join(args, " "), err, b)
	}
	return strings.TrimSpace(string(b)), nil
}

// tip: sha ของ origin/<branch> หรือ "" ถ้าไม่มี
func tip(dir, branch string) string {
	s, _ := git(dir, "rev-parse", "-q", "--verify", "refs/remotes/origin/"+branch)
	return s
}

func abbrev(sha string) string { return sha[:min(7, len(sha))] }

func pick(dir string, names ...string) string {
	for _, n := range names {
		if tip(dir, n) != "" {
			return n
		}
	}
	return ""
}

// commits: git log --oneline ตาม revs ตัดที่ 30 บรรทัด คืนจำนวนจริงด้วย
func commits(dir string, revs ...string) (string, int) {
	s, _ := git(dir, append([]string{"log", "--oneline", "--no-decorate"}, revs...)...)
	if s == "" {
		return "(ไม่มี)", 0
	}
	l := strings.Split(s, "\n")
	n := len(l)
	if n > 30 {
		l = append(l[:30], fmt.Sprintf("… อีก %d commit", n-30))
	}
	return strings.Join(l, "\n"), n
}

func compareURL(dir, base, head string) (string, error) {
	u, _ := git(dir, "config", "--get", "remote.origin.url")
	m := ghRe.FindStringSubmatch(u)
	if m == nil {
		return "", errors.New("origin ไม่ใช่ GitHub เปิดหน้า PR ให้ไม่ได้")
	}
	return "https://github.com/" + m[1] + "/compare/" + base + "..." + head + "?expand=1", nil
}

// plan: คืนข้อความแผน (มี sha ของทุก branch ที่เกี่ยว จึงจับได้ว่า origin เปลี่ยนหลังเปิดดู) กับฟังก์ชันลงมือ
func plan(dir, step, ver string) (string, func(g gitFn, tmp string) error, error) {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	switch step {
	case "dev":
		src := pick(dir, "db-migration", "db-migrations")
		if src == "" {
			return "", nil, errors.New("ไม่พบ branch db-migration / db-migrations")
		}
		dst := pick(dir, "db-migrations-dev", "db-migration-dev")
		base := dst
		if dst == "" {
			dst, base = "db-migrations-dev", "develop"
		}
		list, n := commits(dir, "origin/"+src, "origin/develop", "^origin/"+base)
		if n == 0 {
			return "", nil, upToDate(fmt.Sprintf("origin/%s มีทุก commit ของ %s และ develop แล้ว", base, src))
		}
		url, err := compareURL(dir, "develop", dst)
		if err != nil {
			return "", nil, err
		}
		if base == dst {
			p("1. ตั้งต้นจาก origin/%s @%s", dst, abbrev(tip(dir, dst)))
		} else {
			p("1. สร้าง %s ใหม่จาก origin/develop @%s", dst, abbrev(tip(dir, base)))
		}
		p("2. merge origin/%s @%s", src, abbrev(tip(dir, src)))
		p("3. merge origin/develop @%s", abbrev(tip(dir, "develop")))
		p("4. git push origin %s", dst)
		p("5. เปิดหน้า PR develop ← %s ให้กด Create pull request เอง\n   %s", dst, url)
		p("\ncommit ที่จะเข้า %s (%d):\n%s", dst, n, list)
		return b.String(), func(g gitFn, tmp string) error {
			if err := g(dir, "worktree", "add", "--detach", tmp, "origin/"+base); err != nil {
				return err
			}
			for _, m := range []string{"origin/" + src, "origin/develop"} {
				if err := g(tmp, "merge", "--no-edit", m); err != nil {
					return fmt.Errorf("merge %s ไม่ผ่าน (conflict ดูไฟล์ด้านบน) ยังไม่ได้ push อะไร", m)
				}
			}
			if err := g(tmp, "push", "origin", "HEAD:refs/heads/"+dst); err != nil {
				return err
			}
			return openURL(url)
		}, nil

	case "stg":
		dst := "specs/" + ver
		dev, old := tip(dir, "develop"), tip(dir, dst)
		if old == "" {
			p("1. สร้าง %s จาก origin/develop @%s", dst, abbrev(dev))
			p("2. git push origin %s", dst)
			return b.String(), func(g gitFn, _ string) error {
				return g(dir, "push", "--force-with-lease=refs/heads/"+dst+":", "origin", "refs/remotes/origin/develop:refs/heads/"+dst)
			}, nil
		}
		in, n := commits(dir, "origin/develop", "^origin/"+dst)
		if n == 0 {
			return "", nil, upToDate(fmt.Sprintf("%s มีทุก commit ของ develop แล้ว", dst))
		}
		own, m := commits(dir, "origin/"+dst, "^origin/develop")
		p("1. rebase origin/%s @%s บน origin/develop @%s", dst, abbrev(old), abbrev(dev))
		p("2. git push --force-with-lease origin %s (ถ้ามีคน push เข้า %s ระหว่างนี้ push จะไม่ผ่าน)", dst, dst)
		p("\ncommit จาก develop ที่จะเข้า %s (%d):\n%s", dst, n, in)
		p("\ncommit ที่มีเฉพาะใน %s จะถูกวางต่อท้าย (%d):\n%s", dst, m, own)
		return b.String(), func(g gitFn, tmp string) error {
			if err := g(dir, "worktree", "add", "--detach", tmp, "origin/"+dst); err != nil {
				return err
			}
			if err := g(tmp, "rebase", "origin/develop"); err != nil {
				return errors.New("rebase ชน conflict ยังไม่ได้ push อะไร")
			}
			return g(tmp, "push", "--force-with-lease=refs/heads/"+dst+":"+old, "origin", "HEAD:refs/heads/"+dst)
		}, nil

	case "uat", "mig":
		src, dst := "specs/"+ver, step+"/"+ver
		s := tip(dir, src)
		if s == "" {
			return "", nil, fmt.Errorf("ไม่พบ origin/%s", src)
		}
		if tip(dir, dst) != "" {
			if n := count(dir, src, dst); n > 0 {
				return "", nil, fmt.Errorf("มี origin/%s อยู่แล้ว แต่ยังขาด %d commit จาก %s · ไม่ทับของเดิม", dst, n, src)
			}
			return "", nil, upToDate(fmt.Sprintf("%s มีทุก commit ของ %s แล้ว", dst, src))
		}
		recent, _ := commits(dir, "-10", "origin/"+src)
		p("1. สร้าง %s จาก origin/%s @%s", dst, src, abbrev(s))
		p("2. git push origin %s", dst)
		p("\ncommit ล่าสุดของ %s:\n%s", src, recent)
		return b.String(), func(g gitFn, _ string) error {
			// lease ว่าง = branch ต้องยังไม่มีบน origin (กันไปเลื่อน branch ที่คนอื่นเพิ่งสร้าง)
			return g(dir, "push", "--force-with-lease=refs/heads/"+dst+":", "origin", "refs/remotes/origin/"+src+":refs/heads/"+dst)
		}, nil

	case "main":
		src := "uat/" + ver
		s := tip(dir, src)
		if s == "" {
			return "", nil, fmt.Errorf("ไม่พบ origin/%s", src)
		}
		list, n := commits(dir, "origin/"+src, "^origin/main")
		if n == 0 {
			return "", nil, upToDate(fmt.Sprintf("main มีทุก commit ของ %s แล้ว", src))
		}
		url, err := compareURL(dir, "main", src)
		if err != nil {
			return "", nil, err
		}
		p("เปิดหน้า PR main ← %s @%s ให้กด Create pull request เอง (ไม่ push อะไร)\n%s", src, abbrev(s), url)
		p("\ncommit ที่จะเข้า main (%d):\n%s", n, list)
		return b.String(), func(gitFn, string) error { return openURL(url) }, nil
	}
	return "", nil, errors.New("step ไม่ถูกต้อง")
}

func deploy(w http.ResponseWriter, r *http.Request) {
	var req struct{ Repo, Ver, Step, Plan string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !slices.ContainsFunc(repos(), func(x repo) bool { return x.Name == req.Repo }) || !slices.Contains(steps, req.Step) ||
		req.Step != "dev" && !verRe.MatchString(req.Ver) {
		http.Error(w, "repo/step/version ไม่ถูกต้อง", http.StatusBadRequest)
		return
	}
	dir := filepath.Join(*root, req.Repo)
	_, err := git(dir, "fetch", "--prune", "origin")
	var text string
	var do func(gitFn, string) error
	if err == nil {
		text, do, err = plan(dir, req.Step, req.Ver)
	}
	if u := upToDate(""); errors.As(err, &u) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Up-To-Date", "1")
		fmt.Fprintf(w, "✔ อัปเดตล่าสุดแล้ว: %s\n", u)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if req.Plan == "" { // เปิดดูแผน
		io.WriteString(w, text)
		return
	}
	if req.Plan != text {
		http.Error(w, "origin เปลี่ยนไปหลังจากเปิดดูแผน ยังไม่ได้ทำอะไร กดใหม่เพื่อดูแผนล่าสุด", http.StatusConflict)
		return
	}

	out := io.MultiWriter(os.Stdout, &flusher{w})
	fmt.Fprintf(out, "→ deploy %s · %s\n%s", req.Step, req.Repo, text)
	tmp, err := os.MkdirTemp("", "mcop-deploy-")
	if err != nil {
		fmt.Fprintf(out, "\n✘ %v\n", err)
		return
	}
	defer func() { os.RemoveAll(tmp); git(dir, "worktree", "prune") }()
	g := func(dir string, args ...string) error {
		fmt.Fprintf(out, "\n$ git %s\n", strings.Join(args, " "))
		c := exec.Command("git", args...)
		c.Dir, c.Env, c.Stdout, c.Stderr = dir, append(os.Environ(), "GIT_TERMINAL_PROMPT=0"), out, out
		return c.Run()
	}
	if err := do(g, tmp); err != nil {
		fmt.Fprintf(out, "\n✘ %v\n", err)
		return
	}
	fmt.Fprintln(out, "\n✔ deploy เสร็จ")
}

// ---- drift: แต่ละ env ตามหลัง env ก่อนหน้าใน flow กี่ commit / กี่ migration (อ่านอย่างเดียว) ----

var migRe = regexp.MustCompile(`^(\d{1,14})_([0-9a-z_\-]+)\.`) // รูปแบบชื่อไฟล์เดียวกับ bun

type driftRow struct {
	Step     string   `json:"step"`
	Branch   string   `json:"branch"`
	Upstream string   `json:"upstream"`
	Missing  string   `json:"missing,omitempty"` // branch ที่ไม่มีบน origin
	Behind   int      `json:"behind"`            // commit ใน upstream ที่ branch นี้ยังไม่มี
	Ahead    int      `json:"ahead"`             // commit ที่มีเฉพาะ branch นี้
	Pending  []string `json:"pending"`           // migration ใน upstream ที่ branch นี้ยังไม่มี
	Last     string   `json:"last"`              // migration ล่าสุดของ branch นี้
}

// migs: migration ใน branch · key = เลข timestamp (ค่าเดียวกับ bun_migrations.name)
func migs(dir, branch string) map[string]string {
	out := map[string]string{}
	s, _ := git(dir, "ls-tree", "--name-only", "refs/remotes/origin/"+branch, "database/migrations/")
	for f := range strings.SplitSeq(s, "\n") {
		if m := migRe.FindStringSubmatch(path.Base(f)); m != nil {
			out[m[1]] = m[1] + "_" + m[2]
		}
	}
	return out
}

func count(dir, in, notIn string) int {
	s, _ := git(dir, "rev-list", "--count", "refs/remotes/origin/"+in, "^refs/remotes/origin/"+notIn)
	n, _ := strconv.Atoi(s)
	return n
}

func drift(dir, ver string) []driftRow {
	specs, rows := "specs/"+ver, []driftRow{}
	for _, p := range [][3]string{ // step, branch, upstream ตาม flow ของปุ่ม deploy
		{"dev", "develop", pick(dir, "db-migration", "db-migrations")},
		{"stg", specs, "develop"},
		{"uat", "uat/" + ver, specs},
		{"mig", "mig/" + ver, specs},
		{"main", "main", "uat/" + ver},
	} {
		r := driftRow{Step: p[0], Branch: p[1], Upstream: p[2], Pending: []string{}}
		switch {
		case tip(dir, r.Branch) == "":
			r.Missing = r.Branch
		case r.Upstream == "":
			r.Missing = "db-migration"
		case tip(dir, r.Upstream) == "":
			r.Missing = r.Upstream
		}
		if r.Missing != r.Branch {
			have := migs(dir, r.Branch)
			if k := slices.Collect(maps.Keys(have)); len(k) > 0 {
				r.Last = have[slices.Max(k)]
			}
			if r.Missing == "" {
				r.Behind, r.Ahead = count(dir, r.Upstream, r.Branch), count(dir, r.Branch, r.Upstream)
				for k, name := range migs(dir, r.Upstream) {
					if _, ok := have[k]; !ok {
						r.Pending = append(r.Pending, name)
					}
				}
				slices.Sort(r.Pending)
			}
		}
		rows = append(rows, r)
	}
	return rows
}

func driftHandler(w http.ResponseWriter, r *http.Request) {
	var req struct{ Repo, Ver string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !slices.ContainsFunc(repos(), func(x repo) bool { return x.Name == req.Repo }) || !verRe.MatchString(req.Ver) {
		http.Error(w, "repo/version ไม่ถูกต้อง", http.StatusBadRequest)
		return
	}
	dir := filepath.Join(*root, req.Repo)
	if _, err := git(dir, "fetch", "--prune", "origin"); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(drift(dir, req.Ver))
}
