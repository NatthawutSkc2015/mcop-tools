// monitor.go: แท็บงานทีม (/monitor/ = ไฟล์ใน ../workload-monitor/public) เปิดให้ทั้ง LAN
// ดึงชีตด้วย workload-monitor/build.py ทุก 1 นาทีและตอนกดซิงค์ · tag env ที่ติ๊กบนหน้าเว็บเก็บใน public/envs.json ไม่เขียนกลับชีต
// ponytail: ใครใน LAN ก็ติ๊ก/กดซิงค์ได้ ไม่มี login หรือประวัติ เพิ่มเมื่อการติ๊กผิดเริ่มมีผล
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	monitorDir    = "../workload-monitor"
	deployEnvs    = []string{"dev", "stg", "uat", "mig", "main"}
	taskID        = regexp.MustCompile(`^[A-Z]{1,5}[0-9]{1,8}$`)
	pullMu, envMu sync.Mutex
	lastPull      time.Time
	failing       bool // log แค่ครั้งแรกที่ซิงค์พัง ไม่ให้ log ของ migrate จมทุกนาทีตอนเน็ตหลุด
)

func pythonCandidates(goos string) [][]string {
	candidates := [][]string{{"python3"}, {"python"}}
	if goos == "windows" {
		return [][]string{{"py", "-3"}, {"python"}, {"python3"}}
	}
	return candidates
}

func pythonCommand() (string, []string, error) {
	for _, candidate := range pythonCandidates(runtime.GOOS) {
		if path, err := exec.LookPath(candidate[0]); err == nil {
			return path, candidate[1:], nil
		}
	}
	return "", nil, fmt.Errorf("ไม่พบ Python 3 ใน PATH (Windows: ติดตั้ง Python แล้วเลือก Add python.exe to PATH)")
}

// pull: รัน build.py ทีละครั้ง (loop กับปุ่มซิงค์จะไม่เขียน data.json พร้อมกัน) คืนบรรทัดสุดท้าย เช่น "CHANGED 120"
// ponytail: ข้ามถ้าเพิ่งดึงสำเร็จไม่ถึง 10 วิ กันคนกดรัวจน Google บล็อก · port build.py เป็น Go ถ้าไม่ต้องการพึ่ง Python
func pull() (string, error) {
	pullMu.Lock()
	defer pullMu.Unlock()
	if time.Since(lastPull) < 10*time.Second {
		return "RECENT", nil
	}
	python, args, err := pythonCommand()
	if err != nil {
		return err.Error(), err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	args = append(args, "-I", filepath.Join(monitorDir, "build.py"))
	out, err := exec.CommandContext(ctx, python, args...).CombinedOutput()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	msg := lines[len(lines)-1]
	if err != nil {
		if msg == "" {
			msg = err.Error()
		}
		if !failing {
			log.Printf("งานทีม: ซิงค์ไม่ได้ %v %s", err, msg)
		}
		failing = true
		return msg, err
	}
	lastPull, failing = time.Now(), false
	if strings.HasPrefix(msg, "CHANGED") {
		log.Print("งานทีม: ", msg)
	}
	return msg, nil
}

func syncHandler(w http.ResponseWriter, _ *http.Request) {
	msg, err := pull()
	if err != nil {
		http.Error(w, msg, http.StatusBadGateway)
		return
	}
	io.WriteString(w, msg)
}

// setEnv: ติ๊ก/เอาติ๊กออก 1 tag คืนทั้ง map · ไฟล์เสียให้ error ไม่เขียนทับเป็น {}
func setEnv(id, env string, on bool) ([]byte, error) {
	envMu.Lock()
	defer envMu.Unlock()
	file := filepath.Join(monitorDir, "public", "envs.json")
	tags := map[string][]string{}
	if b, err := os.ReadFile(file); err == nil {
		if err := json.Unmarshal(b, &tags); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var keep []string
	for _, e := range deployEnvs { // เรียงตาม deployEnvs เสมอ
		if e == env && on || e != env && slices.Contains(tags[id], e) {
			keep = append(keep, e)
		}
	}
	if keep == nil {
		delete(tags, id)
	} else {
		tags[id] = keep
	}
	b, err := json.Marshal(tags)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(file+".tmp", b, 0o644); err != nil {
		return nil, err
	}
	return b, os.Rename(file+".tmp", file) // atomic: หน้าเว็บไม่เจอไฟล์ครึ่งๆ
}

func envHandler(w http.ResponseWriter, r *http.Request) {
	var req struct { // {"id": "KC1234", "env": "stg", "on": true}
		ID, Env string
		On      *bool
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1000)).Decode(&req) != nil ||
		!taskID.MatchString(req.ID) || !slices.Contains(deployEnvs, req.Env) || req.On == nil {
		http.Error(w, "ต้องเป็น {id, env, on}", http.StatusBadRequest)
		return
	}
	b, err := setEnv(req.ID, req.Env, *req.On)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}
