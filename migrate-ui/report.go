// report.go: แท็บ Report — อ่านชื่อ .bru ใน mcop-api-spec/bruno/API Spec แล้วจัดกลุ่มตาม status icon
// นับเฉพาะ icon ในชื่อ request (เหมือน generate_api_update_report.sh) ยอดจึงตรงกับ api-update-report.txt
// ponytail: สแกนไฟล์ใหม่ทุกครั้งที่โหลด (ไม่มี cache) — เพิ่ม cache เมื่อช้าเกินรับได้
package main

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed report.html
var reportPage []byte

// ลำดับ + ความหมายตามทีม (💣 ยังไม่มี label ทางการ)
var reportIcons = []struct{ Icon, Label string }{
	{"🚑", "BE: รอตรวจสอบ API ที่มีการปรับแก้"},
	{"🟡", "รอปรับ spec ตาม flow ใหม่ที่มีเปลี่ยน"},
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

func scanReport() []reportGroup {
	groups := make([]reportGroup, len(reportIcons))
	for i, ic := range reportIcons {
		groups[i] = reportGroup{Icon: ic.Icon, Label: ic.Label, Items: []reportItem{}}
	}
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
		item := reportItem{Method: method, Path: path, Name: name, Dir: dirOf(rel), Domain: domainOf(rel)}
		for i, ic := range reportIcons {
			if hasIcon(name, ic.Icon) {
				groups[i].Items = append(groups[i].Items, item)
				groups[i].Count++
			}
		}
		return nil
	})
	return groups
}

func reportData(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]any{"groups": scanReport()})
}
