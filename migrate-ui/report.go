// report.go: แท็บ Report — อ่านชื่อ .bru ใน bruno/API Spec ของ branch หลักบน GitHub (mcop-api-spec) แล้วจัดกลุ่มตาม status icon
// นับเฉพาะ icon ในชื่อ request (เหมือน generate_api_update_report.sh) ยอดจึงตรงกับ api-update-report.txt
// เปลี่ยน icon จากหน้าเว็บ = แก้ name: + rename ไฟล์ใน working tree ของ ../mcop-api-spec (ไม่ commit ให้ · report เห็นหลัง push เข้า main)
// ponytail: fetch + archive ใหม่ทุกครั้งที่โหลด (ไม่มี cache ผลสแกน) — เพิ่ม cache เมื่อช้าเกินรับได้
package main

import (
	"archive/tar"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const specDir = "bruno/API Spec"

var (
	specURL = "https://github.com/gritconsultant/mcop-api-spec.git"
	specGit = func() string { d, _ := os.UserCacheDir(); return filepath.Join(d, "mcop-tools", "mcop-api-spec.git") }() // bare repo เก็บแค่ที่ fetch มา
	specMu  sync.Mutex // กัน 2 request fetch ซ้อนกันใน repo เดียว (git lock)
)

// specRun: git ใน bare repo cache (เรียกตอนถือ specMu)
func specRun(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", specGit}, args...)...).Output()
	if ee, ok := err.(*exec.ExitError); ok {
		err = fmt.Errorf("git %s: %s", args[0], bytes.TrimSpace(ee.Stderr))
	}
	return out, err
}

// specTar: fetch branch หลัก (HEAD ของ GitHub) พร้อม history (reportTask ใช้หา spec เวอร์ชันก่อน) แล้วคืนโฟลเดอร์ API Spec เป็น tar · auth ใช้ credential ของ git ในเครื่อง
func specTar() ([]byte, error) {
	specMu.Lock()
	defer specMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := os.MkdirAll(specGit, 0o755); err != nil {
		return nil, err
	}
	if _, err := specRun(ctx, "init", "-q", "--bare"); err != nil { // ซ้ำได้ ไม่ทับของเดิม
		return nil, err
	}
	fetch := []string{"fetch", "-q", specURL, "HEAD"}
	if _, err := os.Stat(filepath.Join(specGit, "shallow")); err == nil {
		fetch = append(fetch, "--unshallow") // cache เดิมที่ fetch แบบ depth 1
	}
	if _, err := specRun(ctx, fetch...); err != nil {
		return nil, err
	}
	return specRun(ctx, "archive", "FETCH_HEAD", specDir)
}

// reportTask: GET ?file= · ให้ Claude สรุปเป็นภาษาไทยว่า spec เปลี่ยนอะไร → ข้อ checklist ของ task
func reportTask(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("file")
	if !filepath.IsLocal(rel) || path.Ext(rel) != ".bru" {
		http.Error(w, "file ไม่ถูกต้อง", http.StatusBadRequest)
		return
	}
	input, err := specDiff(r.Context(), specDir+"/"+rel)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	changes := []string{"ไม่พบการเปลี่ยน spec"}
	if input != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		if changes, err = summarize(ctx, input); err != nil {
			http.Error(w, "Claude สรุปไม่ได้: "+err.Error(), http.StatusBadGateway)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]any{"changes": changes})
}

// specDiff: diff ของ spec ปัจจุบัน (FETCH_HEAD ของการโหลด report ล่าสุด) กับเวอร์ชันที่ BE ทำเสร็จล่าสุด เป็นข้อความส่งให้ Claude · "" = ไม่มีอะไรเปลี่ยน
// baseline = commit เก่าสุดของช่วง ♻️ / ✍️ ล่าสุด (ตอน BE flip เสร็จ) ไม่ใช่ "ก่อนมี 🚑" เพราะ SA มักแก้ spec ก่อนแล้วค่อยเปลี่ยน icon
// ดู icon จาก name: ใน meta (เหมือน report) — หลายไฟล์ไม่ได้ rename ตาม · ไม่เคยมี ♻️ / ✍️ = ส่ง spec ทั้งไฟล์ (ทั้งเส้นเป็นงานใหม่)
func specDiff(ctx context.Context, file string) (string, error) {
	specMu.Lock()
	defer specMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	// -z --name-only: "hash\0\npath\0" ต่อ commit (ใหม่→เก่า, path ตาม rename ณ commit นั้น)
	hist, err := specRun(ctx, "log", "FETCH_HEAD", "--follow", "--no-merges", "--format=%H", "--name-only", "-z", "--", file)
	if err != nil {
		return "", err
	}
	base, f := "", strings.Split(string(hist), "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		rev := strings.TrimSpace(f[i]) + ":" + strings.TrimSpace(f[i+1])
		b, err := specRun(ctx, "show", rev)
		if err != nil {
			return "", err
		}
		m := bruName.FindSubmatch(b)
		done := m != nil && bytes.ContainsAny(m[1], "♻✍") // ไม่สน variation selector
		if !done && base != "" {
			break
		}
		if done {
			base = rev
		}
	}
	if base == "" {
		cur, err := specRun(ctx, "show", "FETCH_HEAD:"+file)
		return "เส้นนี้ยังไม่เคยมีเวอร์ชันที่ BE ทำเสร็จ (♻️ / ✍️) — สรุปงานทั้งเส้นจาก spec ปัจจุบัน:\n\n" + string(cur), err
	}
	d, err := specRun(ctx, "diff", "--no-color", base, "FETCH_HEAD:"+file)
	if err != nil || len(d) == 0 {
		return "", err
	}
	return "spec ที่เปลี่ยนจากเวอร์ชันที่ BE ทำเสร็จล่าสุด (unified diff):\n\n" + string(d), nil
}

const taskPrompt = `คุณช่วยทีม Backend เขียน checklist ของ task จากการเปลี่ยนแปลง API spec (ไฟล์ Bruno .bru: method + url, params, body, docs, example)

- ตอบเป็นข้อ ๆ บรรทัดละ 1 ข้อ ภาษาไทยสั้น ๆ แบบรายการงาน ไม่มี bullet เลขข้อ คำนำ หรือสรุปท้าย
- บอกสิ่งที่ BE ต้องทำ: field ที่เพิ่ม/ลบ/เปลี่ยน, validation, เงื่อนไขธุรกิจ, error case ใหม่ — รวมเรื่องที่เกี่ยวกันเป็นข้อเดียว
- ชื่อ field / endpoint / ค่า คงเป็นภาษาอังกฤษใน backtick
- ไม่นับการเปลี่ยนชื่อ / icon / seq ใน meta และไม่ต้องใส่ "เช็ค flow ใน Bruno", "ปรับ smock test", "เปลี่ยน icon" (ระบบเติมให้)
- ถ้าไม่มีอะไรเปลี่ยนนอกจาก icon ให้ตอบบรรทัดเดียว: ไม่พบการเปลี่ยน spec

ตัวอย่างข้อที่ดี:
รองรับเกลี่ยหนี้อัตโนมัติ / แบ่งยอดเอง
เพิ่มและ validate ฟิลด์เงินต้น-ดอกเบี้ย
ตรวจสอบ contract และยอด Lending
ไม่ commit เมื่อ Lending ไม่สำเร็จ`

// summarize: ให้ Claude สรุป input เป็นข้อ checklist ภาษาไทย ผ่าน claude CLI (ใช้ login ของ Claude Code ในเครื่อง ไม่ต้องมี API key) · เทสต์สลับเป็นตัวปลอม
var summarize = func(ctx context.Context, input string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "claude", "-p", "--model", "opus", "--effort", "low", "--tools", "", "--system-prompt", taskPrompt,
		"--strict-mcp-config", "--no-session-persistence", "--disable-slash-commands")
	cmd.Dir = os.TempDir() // ไม่โหลด CLAUDE.md ของ repo ไหน
	cmd.Stdin = strings.NewReader(input)
	text, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); ok { // claude -p บอก error (เช่นยังไม่ login) ทาง stdout ด้วย
		err = fmt.Errorf("claude: %s", bytes.TrimSpace(append(text, ee.Stderr...)))
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for ln := range strings.SplitSeq(string(text), "\n") {
		if ln = strings.TrimSpace(strings.TrimLeft(ln, "-*•[] \t")); ln != "" {
			out = append(out, ln)
		}
	}
	return out, nil
}

//go:embed report.html
var reportPage []byte

// ลำดับ = priority (🟡 มาก่อน) + ความหมายตามทีม (💣 ยังไม่มี label ทางการ) · การ์ดในหน้า + dropdown icon เรียงตามนี้
var reportIcons = []struct{ Icon, Label string }{
	{"🟡", "รอปรับ spec ตาม flow ใหม่ที่มีเปลี่ยน"},
	{"🚑", "BE: รอตรวจสอบ API ที่มีการปรับแก้"},
	{"🔷", "BE: เข้าตรวจสอบ API เพราะมีการปรับแก้ไข"},
	{"♻️", "FE: เข้าตรวจสอบ เพราะมีการปรับ Specs จาก BE"},
	{"💣", "ยังไม่กำหนดความหมาย"},
	{"❌", "ยกเลิกการใช้งานเส้นนี้"},
}

// domain ที่จับจากชื่อโฟลเดอร์ (เทียบแบบไม่สนตัวพิมพ์ — เช่นโฟลเดอร์จริงชื่อ sarabun) · Welfare แยกเช็คก่อน, ที่เหลือ = Other
var reportDomains = []string{"Finance", "Account", "HRM", "Supply", "Member", "Event", "Meeting", "Notification", "Sarabun", "Investment"}

var (
	bruName   = regexp.MustCompile(`(?m)^\s*name:\s*(.+)$`)
	bruMethod = regexp.MustCompile(`(?s)\b(get|post|put|patch|delete|head|options|ws)\s*\{\s*url:\s*([^\n]+)`)
)

type reportItem struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Name   string `json:"name"`
	Base   string `json:"base"`   // name ที่ตัด icon ออกแล้ว
	File   string `json:"file"`   // path ไฟล์ใต้ API Spec (คั่น /) ส่งกลับมาตอนเปลี่ยน icon
	Dir    string `json:"dir"`    // path โฟลเดอร์แบบ "api-auth > Finance > Latest > Me"
	Domain string `json:"domain"` // ใช้กับปุ่มกรอง
}

// dirOf: โฟลเดอร์ที่ไฟล์อยู่ (rel คั่น /) คั่นด้วย " > " (ตัดชื่อไฟล์ออก)
func dirOf(rel string) string {
	d := path.Dir(rel)
	if d == "." {
		return ""
	}
	return strings.ReplaceAll(d, "/", " > ")
}

type reportGroup struct {
	Icon  string       `json:"icon"`
	Label string       `json:"label"`
	Count int          `json:"count"`
	Items []reportItem `json:"items"`
}

// specRoot: โฟลเดอร์ "API Spec" ใน clone local ของ mcop-api-spec (นับจาก -root เดียวกับ service repos) · ใช้แค่ตอนเปลี่ยน icon
func specRoot() string {
	return filepath.Join(*root, "mcop-api-spec", filepath.FromSlash(specDir))
}

func domainOf(rel string) string {
	parts := strings.Split(path.Dir(rel), "/")
	for _, p := range parts {
		if strings.EqualFold(p, "Welfare") {
			return "Welfare"
		}
	}
	for i := len(parts) - 1; i >= 0; i-- { // domain ที่ใกล้ไฟล์สุด
		for _, d := range reportDomains {
			if strings.EqualFold(parts[i], d) {
				return d // คืนชื่อมาตรฐาน (เช่น sarabun → Sarabun)
			}
		}
	}
	return "Other"
}

// hasIcon: ♻️ ในชื่ออาจไม่มี variation selector (♻) — เช็คทั้งสองแบบ
func hasIcon(name, icon string) bool {
	return strings.Contains(name, icon) ||
		(icon == "♻️" && strings.Contains(name, "♻"))
}

// stripIcons: ตัด status icon หน้าชื่อออกให้หมด (อาจมีหลายตัว / ♻ ไม่มี variation selector)
func stripIcons(s string) string {
	for prev := ""; prev != s; {
		prev = s
		for _, ic := range reportIcons {
			s = strings.TrimPrefix(s, ic.Icon)
		}
		s = strings.TrimSpace(strings.TrimPrefix(s, "♻"))
	}
	return s
}

func withIcon(icon, s string) string {
	if icon == "" {
		return s
	}
	return icon + " " + s
}

// setReportIcon: POST {file, icon} · icon "" = เอา icon ออก
// แก้ name: ใน meta + rename ไฟล์ให้ icon ตรงกัน (ทีมเปลี่ยน icon ด้วยการ rename แบบนี้อยู่แล้ว)
func setReportIcon(w http.ResponseWriter, r *http.Request) {
	var req struct{ File, Icon string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	known := slices.ContainsFunc(reportIcons, func(ic struct{ Icon, Label string }) bool { return ic.Icon == req.Icon })
	rel := filepath.FromSlash(req.File)
	if (req.Icon != "" && !known) || !filepath.IsLocal(rel) || filepath.Ext(rel) != ".bru" {
		http.Error(w, "icon หรือ file ไม่ถูกต้อง", http.StatusBadRequest)
		return
	}
	dir, err := os.OpenRoot(specRoot()) // os.Root: .. หรือ symlink พาออกนอก API Spec ไม่ได้
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer dir.Close()
	b, err := dir.ReadFile(rel)
	if err != nil {
		http.Error(w, "ไม่พบไฟล์ใน ../mcop-api-spec (อยู่ branch อื่น หรือยังไม่ pull?)", http.StatusNotFound)
		return
	}
	text := string(b)
	m := bruName.FindStringSubmatchIndex(text)
	base := strings.TrimSuffix(filepath.Base(rel), ".bru")
	if m == nil || stripIcons(base) == "" {
		http.Error(w, "ไฟล์นี้ไม่มี name: ให้เปลี่ยน", http.StatusUnprocessableEntity)
		return
	}
	end := m[2] + len(strings.TrimRight(text[m[2]:m[3]], " \t\r"))
	name := withIcon(req.Icon, stripIcons(text[m[2]:end]))
	newRel := filepath.Join(filepath.Dir(rel), withIcon(req.Icon, stripIcons(base))+".bru")
	if newRel != rel {
		if _, err := dir.Stat(newRel); err == nil {
			http.Error(w, "มีไฟล์ "+filepath.Base(newRel)+" อยู่แล้ว", http.StatusConflict)
			return
		}
	}
	if err := dir.WriteFile(rel, []byte(text[:m[2]]+name+text[end:]), 0o644); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if newRel != rel {
		if err := dir.Rename(rel, newRel); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]string{"file": filepath.ToSlash(newRel), "name": name})
}

// scanReport: อ่าน tar จาก specTar (ชื่อไฟล์ขึ้นต้นด้วย specDir/)
func scanReport(r io.Reader) ([]reportGroup, error) {
	groups := make([]reportGroup, len(reportIcons))
	for i, ic := range reportIcons {
		groups[i] = reportGroup{Icon: ic.Icon, Label: ic.Label, Items: []reportItem{}}
	}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return groups, nil
		}
		if err != nil {
			return nil, err
		}
		rel, ok := strings.CutPrefix(h.Name, specDir+"/")
		base := path.Base(rel)
		if !ok || h.Typeflag != tar.TypeReg || path.Ext(rel) != ".bru" ||
			base == "folder.bru" || base == "🟡 ❌ 🚑 🔷 ♻️ 💣.bru" { // ข้าม folder + request placeholder
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		text := string(b)
		m := bruName.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		name := strings.TrimSpace(m[1])
		method, url := "", ""
		if mm := bruMethod.FindStringSubmatch(text); mm != nil {
			method = strings.ToUpper(mm[1])
			url = strings.TrimSpace(mm[2])
		}
		item := reportItem{Method: method, Path: url, Name: name, Base: stripIcons(name), File: rel, Dir: dirOf(rel), Domain: domainOf(rel)}
		for i, ic := range reportIcons {
			if hasIcon(name, ic.Icon) {
				groups[i].Items = append(groups[i].Items, item)
				groups[i].Count++
			}
		}
	}
}

func reportData(w http.ResponseWriter, _ *http.Request) {
	b, err := specTar()
	var groups []reportGroup
	if err == nil {
		groups, err = scanReport(bytes.NewReader(b))
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]any{"groups": groups, "specRoot": filepath.ToSlash(specRoot())}) // specRoot: ให้ปุ่ม copy folder ได้ full path
}
