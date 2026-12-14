// Package mapreports: แท็บ Map Reports UI — หน้า report ของ mcop-web-manage-v2 ยิง API อะไรบ้าง (data.json · เดิมแปลงจาก mcop-financial-reports-api.xlsx)
// Sync = clone branch หลัก (HEAD) ของ repo FE จาก GitHub แล้วให้ Claude อ่านโค้ดทีละชีต (ขนานกัน) เขียน data.json ใหม่ · ชีตไหนพัง = ไม่เขียนเลย
// ไม่มีด่านในตัว: migrate-ui mount ไว้ที่ /map/ หลังด่านเฉพาะเครื่องนี้ + CrossOriginProtection
// ponytail: วิเคราะห์ใหม่ทุกชีตทุกครั้ง (ไม่เช็กว่า commit FE เปลี่ยนไหม) — เก็บ commit ที่ sync ล่าสุดไว้ข้ามเมื่อ sync บ่อยจนเปลือง
package mapreports

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type sheet struct {
	Name string     `json:"name"`
	Rows [][]string `json:"rows"` // แถวแรก = หัวตาราง · ช่องที่ merge ใน Excel ใส่ค่าซ้ำทุกแถว
}

var (
	feURL = "https://github.com/gritconsultant/mcop-web-manage-v2.git" // auth ใช้ credential ของ git ในเครื่อง
	busy  sync.Mutex                                                  // sync ทีละครั้ง (Claude 4 ตัวต่อรอบ)
)

const prompt = `คุณดูแลตาราง "Map Reports UI": หน้า report แต่ละหน้าของเว็บ mcop-web-manage-v2 (Nuxt/Vue — โค้ดอยู่ใน working directory นี้) ยิง API อะไรบ้าง

Input = JSON ชีตเดียว {name, rows}: name = ชื่อกลุ่มเมนูรายงานใน sidebar, rows[0] = หัวคอลัมน์ (บรรทัดถัดไปในหัว = ความหมายของ placeholder), rows[1:] = ข้อมูลเดิมที่อาจล้าสมัย
งาน: ตรวจข้อมูลเดิมกับโค้ดปัจจุบันทีละรายงาน แล้วคืน rows ใหม่ทั้งหมดของชีตนี้ ไม่รวมแถวหัว

- รายงานในกลุ่มนี้ดูจาก components/Navigation/Sidebar.vue (matchPaths) และเมนูย่อยใน layers/reports/layouts/ — เพิ่มรายงานที่ยังไม่มี ตัดรายงานที่ไม่อยู่ในเมนูแล้ว เรียงตามเมนู
- หน้าอยู่ที่ layers/reports/pages/reports/** · url + method อยู่ในไฟล์ service/** · dropdown มักมาจาก composables/ หรือ components/
- 1 แถว = การยิง API 1 แบบ (ค้นหา/ตาราง, Export Excel, PDF, Dropdown …, แท็บ …) · หน้า PDF / หน้าย่อยที่เปิดจากรายงาน อยู่ใต้รายงานนั้นพร้อม Route ของหน้านั้นเอง
- ทุกแถวใส่ ลำดับ / ชื่อรายงาน / Route ให้ครบแม้ซ้ำแถวบน · ลำดับ = 1, 2, 3 … ตามเมนู
- Query string = ค่าที่ส่งจริงตอนเปิดหน้า (ไล่ค่า default ของ reactive + onMounted) ใช้ placeholder ตามหัวคอลัมน์ · ไม่ยิงตอนเปิดหน้า เขียน "ไม่ยิงตอนเปิดหน้า — <ยิงเมื่อไร> ส่ง: <query>"
- หมายเหตุ = สิ่งที่ผิดสังเกต / ไม่สอดคล้อง สั้น ๆ ภาษาไทย (เช่น export ไม่ส่ง filter ที่หน้าใช้, ส่ง param ซ้ำ, path ต่างจากเส้นพี่น้อง) ไม่มีให้เว้นว่าง · หมายเหตุเดิมต้องเช็กว่ายังจริง
- แถวที่โค้ดไม่เปลี่ยน คงข้อความเดิมทุกตัวอักษร (diff จะได้อ่านง่าย) · แถวใหม่เขียนสไตล์เดียวกับข้อมูลเดิม
- ยึดโค้ดเท่านั้น ห้ามเดา หาไม่เจอให้บอกในหมายเหตุ`

// analyze: ให้ Claude อ่านโค้ด FE ใน dir แล้วคืนแถวข้อมูลใหม่ของชีต (ไม่รวมหัว) ผ่าน claude CLI (ใช้ login ของ Claude Code ในเครื่อง) · เทสต์สลับเป็นตัวปลอม
// --setting-sources user: โหลดแค่ ~/.claude/settings.json (auth / ANTHROPIC_* อยู่ใน env ตรงนั้น) ไม่โหลด settings / hook ของ repo ที่ clone มา
// (ห้ามใช้ --restricted: มันข้าม user settings ด้วย → ไม่มี key → ตกไปใช้ OAuth ที่หมดอายุ)
var analyze = func(ctx context.Context, dir string, s sheet) ([][]string, error) {
	n := len(s.Rows[0])
	schema := fmt.Sprintf(`{"type":"object","properties":{"rows":{"type":"array","minItems":1,"items":{"type":"array","minItems":%d,"maxItems":%d,"items":{"type":"string"}}}},"required":["rows"],"additionalProperties":false}`, n, n)
	in, _ := json.Marshal(s)
	cmd := exec.CommandContext(ctx, "claude", "-p", "--model", "opus", "--effort", "medium", "--setting-sources", "user", "--tools", "Read,Grep,Glob",
		"--system-prompt", prompt, "--json-schema", schema, "--output-format", "json",
		"--strict-mcp-config", "--no-session-persistence", "--disable-slash-commands")
	cmd.Dir, cmd.Stdin = dir, bytes.NewReader(in)
	out, err := cmd.Output()
	var res struct {
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
		Out     struct {
			Rows [][]string `json:"rows"`
		} `json:"structured_output"`
	}
	if jerr := json.Unmarshal(out, &res); jerr != nil { // claude -p บอก error (เช่นยังไม่ login) ทาง stdout
		return nil, fmt.Errorf("claude: %v %s", err, bytes.TrimSpace(out))
	}
	if res.IsError || err != nil {
		return nil, fmt.Errorf("claude: %v %s", err, res.Result)
	}
	return res.Out.Rows, nil
}

// encode: 1 แถว = 1 บรรทัด ให้ diff หลัง sync อ่านง่าย · ไม่ escape & < > (query string อ่านออก)
func encode(sheets []sheet) []byte {
	js := func(v any) string {
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		e.Encode(v)
		return strings.TrimSuffix(b.String(), "\n")
	}
	out := make([]string, len(sheets))
	for i, s := range sheets {
		rows := make([]string, len(s.Rows))
		for j, r := range s.Rows {
			rows[j] = js(r)
		}
		out[i] = fmt.Sprintf("{\"name\": %s, \"rows\": [\n%s\n]}", js(s.Name), strings.Join(rows, ",\n"))
	}
	return []byte("[\n" + strings.Join(out, ",\n") + "\n]\n")
}

// syncData: clone FE (depth 1) → Claude วิเคราะห์ทุกชีตขนานกัน → เขียน data.json ทับแบบ atomic · คืน commit ที่ใช้
func syncData(ctx context.Context, file string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	var sheets []sheet
	if err := json.Unmarshal(b, &sheets); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp("", "mcop-map-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if out, err := exec.CommandContext(ctx, "git", "clone", "-q", "--depth", "1", feURL, tmp).CombinedOutput(); err != nil {
		return "", fmt.Errorf("git clone: %s", bytes.TrimSpace(out))
	}
	head, err := exec.CommandContext(ctx, "git", "-C", tmp, "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "", err
	}
	errs := make([]error, len(sheets))
	var wg sync.WaitGroup
	for i := range sheets {
		wg.Go(func() {
			s := sheets[i]
			if len(s.Rows) == 0 {
				errs[i] = fmt.Errorf("%s: ไม่มีแถวหัว", s.Name)
				return
			}
			rows, err := analyze(ctx, tmp, s)
			if err == nil && (len(rows) == 0 || slices.ContainsFunc(rows, func(r []string) bool { return len(r) != len(s.Rows[0]) })) {
				err = errors.New("จำนวนคอลัมน์ไม่ตรงหัวตาราง")
			}
			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", s.Name, err)
				return
			}
			sheets[i].Rows = append(s.Rows[:1:1], rows...)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return "", err
	}
	if err := os.WriteFile(file+".tmp", encode(sheets), 0o644); err != nil {
		return "", err
	}
	return string(bytes.TrimSpace(head)), os.Rename(file+".tmp", file)
}

// Handler: GET /map/ = index.html, /map/data.json (อ่านจาก dir ทุกครั้ง แก้ไฟล์แล้วรีเฟรชเห็นเลย) · POST /map/sync
func Handler(dir string) http.Handler {
	file := filepath.Join(dir, "data.json")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /map/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(dir, "index.html"))
	})
	mux.HandleFunc("GET /map/data.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, file)
	})
	mux.HandleFunc("POST /map/sync", func(w http.ResponseWriter, r *http.Request) {
		if !busy.TryLock() {
			http.Error(w, "กำลัง sync อยู่", http.StatusConflict)
			return
		}
		defer busy.Unlock()
		// ปิดแท็บระหว่างรอ = sync ต่อจนเขียนไฟล์เสร็จ (ไม่ทิ้งงานที่ Claude อ่านไปแล้ว)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Minute)
		defer cancel()
		commit, err := syncData(ctx, file)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"commit": commit})
	})
	return mux
}
