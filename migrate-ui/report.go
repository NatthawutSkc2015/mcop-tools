// report.go: แท็บ Report — อ่านชื่อ .bru ใน mcop-api-spec/bruno/API Spec แล้วจัดกลุ่มตาม status icon
// นับเฉพาะ icon ในชื่อ request (เหมือน generate_api_update_report.sh) ยอดจึงตรงกับ api-update-report.txt
// เปลี่ยน icon จากหน้าเว็บ = แก้ name: + rename ไฟล์ใน working tree (ไม่ commit ให้)
// ponytail: สแกนไฟล์ใหม่ทุกครั้งที่โหลด (ไม่มี cache) — เพิ่ม cache เมื่อช้าเกินรับได้
package main

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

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

// noneIcon: sentinel ของกลุ่ม "ยังไม่จัดสถานะ" — ไม่ใช่ status จริง, หน้าเว็บกันไม่ให้เลือกตัวนี้ใน dropdown
const noneIcon = "⬜"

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

// dirOf: โฟลเดอร์ที่ไฟล์อยู่ คั่นด้วย " > " (ตัดชื่อไฟล์ออก)
func dirOf(rel string) string {
	d := filepath.Dir(rel)
	if d == "." {
		return ""
	}
	return strings.ReplaceAll(d, string(os.PathSeparator), " > ")
}

type reportGroup struct {
	Icon  string       `json:"icon"`
	Label string       `json:"label"`
	Count int          `json:"count"`
	Items []reportItem `json:"items"`
}

// specRoot: โฟลเดอร์ "API Spec" ใน mcop-api-spec (นับจาก -root เดียวกับ service repos)
func specRoot() string {
	return filepath.Join(*root, "mcop-api-spec", "bruno", "API Spec")
}

func domainOf(rel string) string {
	parts := strings.Split(filepath.Dir(rel), string(os.PathSeparator))
	for _, p := range parts {
		if strings.EqualFold(p, "Welfare") {
			return "Welfare"
		}
		if strings.EqualFold(p, "api-queue") { // ทุกเส้นใต้ api-queue = Queue (sub-folder ไม่ตรง domain ไหน)
			return "Queue"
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
		http.Error(w, "ไม่พบไฟล์ (รีเฟรชก่อน)", http.StatusNotFound)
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

func scanReport() []reportGroup {
	groups := make([]reportGroup, len(reportIcons))
	for i, ic := range reportIcons {
		groups[i] = reportGroup{Icon: ic.Icon, Label: ic.Label, Items: []reportItem{}}
	}
	none := reportGroup{Icon: noneIcon, Label: "ยังไม่จัดสถานะ (ติด icon ได้จากหน้านี้)", Items: []reportItem{}}
	rootDir := specRoot()
	filepath.Walk(rootDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".bru") {
			return nil
		}
		base := filepath.Base(p)
		if base == "folder.bru" || base == "🟡 ❌ 🚑 🔷 ♻️ 💣.bru" { // ข้าม folder + request placeholder
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		text := string(b)
		m := bruName.FindStringSubmatch(text)
		if m == nil {
			return nil
		}
		name := strings.TrimSpace(m[1])
		method, path := "", ""
		if mm := bruMethod.FindStringSubmatch(text); mm != nil {
			method = strings.ToUpper(mm[1])
			path = strings.TrimSpace(mm[2])
		}
		rel, _ := filepath.Rel(rootDir, p)
		item := reportItem{Method: method, Path: path, Name: name, Base: stripIcons(name), File: filepath.ToSlash(rel), Dir: dirOf(rel), Domain: domainOf(rel)}
		matched := false
		for i, ic := range reportIcons {
			if hasIcon(name, ic.Icon) {
				groups[i].Items = append(groups[i].Items, item)
				groups[i].Count++
				matched = true
			}
		}
		if !matched { // ชื่อไม่มี status icon เลย → ยังไม่จัดสถานะ
			none.Items = append(none.Items, item)
			none.Count++
		}
		return nil
	})
	return append(groups, none)
}

func reportData(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]any{"groups": scanReport()})
}
