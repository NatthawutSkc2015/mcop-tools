package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDeployFlow: ไล่ทุก step กับ bare repo ในเครื่องที่ทำตัวเป็น origin
func TestDeployFlow(t *testing.T) {
	d := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull) // ไม่ใช้ config / hook ของเครื่อง
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@t")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@t")
	var opened []string
	openURL = func(u string) error { opened = append(opened, u); return nil }

	must := func(dir string, args ...string) string {
		t.Helper()
		s, err := git(dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	origin, seed, svc := filepath.Join(d, "origin.git"), filepath.Join(d, "seed"), filepath.Join(d, "svc")
	must(d, "init", "-q", "--bare", "-b", "main", origin)
	must(d, "init", "-q", "-b", "main", seed)
	must(seed, "remote", "add", "origin", "https://github.com/acme/svc.git") // ใช้คำนวณ URL ของหน้า PR
	must(seed, "config", "remote.origin.pushurl", origin)
	commit := func(f string) {
		t.Helper()
		os.WriteFile(filepath.Join(seed, f), []byte(f), 0o644)
		must(seed, "add", f)
		must(seed, "commit", "-qm", f)
	}
	commit("base")
	must(seed, "push", "-q", "origin", "main", "main:develop", "main:db-migration")
	must(seed, "checkout", "-qb", "mig", "main")
	commit("m1")
	must(seed, "push", "-q", "origin", "HEAD:db-migration")
	must(seed, "checkout", "-qb", "dv", "main")
	commit("d1")
	must(seed, "push", "-q", "origin", "HEAD:develop")
	must(d, "clone", "-q", origin, svc)
	must(svc, "remote", "set-url", "origin", "https://github.com/acme/svc.git")
	must(svc, "remote", "set-url", "--push", "origin", origin)
	must(svc, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")

	run := func(step, ver string) {
		t.Helper()
		must(svc, "fetch", "-q", "--prune", origin, "+refs/heads/*:refs/remotes/origin/*")
		text, do, err := plan(svc, step, ver)
		if err != nil {
			t.Fatalf("plan %s: %v", step, err)
		}
		g := func(dir string, args ...string) error { _, err := git(dir, args...); return err }
		if err := do(g, filepath.Join(d, "wt-"+step)); err != nil {
			t.Fatalf("deploy %s: %v\nplan:\n%s", step, err, text)
		}
		git(svc, "worktree", "prune")
	}
	has := func(branch, file string) bool {
		_, err := git(origin, "cat-file", "-e", branch+":"+file)
		return err == nil
	}

	// dev: db-migrations-dev ยังไม่มี → สร้างจาก develop แล้ว merge db-migration เข้า
	run("dev", "")
	if !has("db-migrations-dev", "m1") || !has("db-migrations-dev", "d1") || len(opened) != 1 ||
		opened[0] != "https://github.com/acme/svc/compare/develop...db-migrations-dev?expand=1" {
		t.Fatalf("dev: opened=%v", opened)
	}
	if _, _, err := plan(svc, "dev", ""); !errors.As(err, new(upToDate)) {
		t.Fatalf("dev ซ้ำต้องขึ้นว่าอัปเดตล่าสุดแล้ว: %v", err)
	}

	// stg: ยังไม่มี specs → สร้างจาก develop
	run("stg", "v1")
	if !has("specs/v1", "d1") {
		t.Fatal("stg: specs/v1 ไม่ได้สร้างจาก develop")
	}
	// stg: specs มี commit ของตัวเอง + develop มีของใหม่ → rebase แล้ว force-with-lease ได้ทั้งคู่
	must(seed, "fetch", "-q", origin, "specs/v1")
	must(seed, "checkout", "-qb", "sp", "FETCH_HEAD")
	commit("hotfix")
	must(seed, "push", "-q", "origin", "HEAD:specs/v1")
	must(seed, "checkout", "-q", "dv")
	commit("d2")
	must(seed, "push", "-q", "origin", "HEAD:develop")
	run("stg", "v1")
	if !has("specs/v1", "d2") || !has("specs/v1", "hotfix") {
		t.Fatal("stg rebase: ต้องมีทั้ง d2 จาก develop และ hotfix ของ specs")
	}

	// drift: develop มี migration ที่ main ยังไม่มี, uat ยังไม่ได้ตัด
	os.MkdirAll(filepath.Join(seed, "database", "migrations"), 0o755)
	commit("database/migrations/20250101000000_init.up.sql")
	os.MkdirAll(filepath.Join(seed, "database", "seeders"), 0o755)
	commit("database/seeders/bank.sql")
	must(seed, "push", "-q", "origin", "HEAD:develop")
	must(svc, "fetch", "-q", "--prune", origin, "+refs/heads/*:refs/remotes/origin/*")
	rows := drift(svc, "v1")
	if stg := rows[1]; stg.Behind != 2 || stg.Ahead != 1 || len(stg.Pending) != 1 || stg.Pending[0] != "20250101000000_init" ||
		len(stg.Seeds) != 1 || stg.Seeds[0] != "ใหม่ bank.sql" {
		t.Fatalf("drift stg = %+v", stg)
	}
	if uat := rows[2]; uat.Missing != "uat/v1" {
		t.Fatalf("drift uat = %+v", uat)
	}

	// uat / mig: ตัด branch ใหม่จาก specs, ซ้ำ = error
	run("uat", "v1")
	run("mig", "v1")
	if !has("uat/v1", "hotfix") || !has("mig/v1", "hotfix") {
		t.Fatal("uat/mig ไม่ได้ตัดจาก specs/v1")
	}
	if _, _, err := plan(svc, "uat", "v1"); !errors.As(err, new(upToDate)) {
		t.Fatalf("uat ที่ตรงกับ specs ต้องขึ้นว่าอัปเดตล่าสุดแล้ว: %v", err)
	}

	// main: แค่เปิดหน้า PR ไม่แตะ main
	before := must(origin, "rev-parse", "main")
	run("main", "v1")
	if must(origin, "rev-parse", "main") != before || opened[len(opened)-1] != "https://github.com/acme/svc/compare/main...uat/v1?expand=1" {
		t.Fatalf("main: ต้องแค่เปิด PR opened=%v", opened)
	}

	// rebase conflict: หยุดและไม่ push
	must(seed, "fetch", "-q", origin, "specs/v1")
	must(seed, "checkout", "-qB", "sp", "FETCH_HEAD")
	os.WriteFile(filepath.Join(seed, "base"), []byte("specs"), 0o644)
	must(seed, "commit", "-qam", "specs edits base")
	must(seed, "push", "-q", "origin", "HEAD:specs/v1")
	must(seed, "checkout", "-q", "dv")
	os.WriteFile(filepath.Join(seed, "base"), []byte("develop"), 0o644)
	must(seed, "commit", "-qam", "develop edits base")
	must(seed, "push", "-q", "origin", "HEAD:develop")
	specs := must(origin, "rev-parse", "specs/v1")
	must(svc, "fetch", "-q", "--prune", origin, "+refs/heads/*:refs/remotes/origin/*")
	_, do, err := plan(svc, "stg", "v1")
	if err != nil {
		t.Fatal(err)
	}
	quiet := func(dir string, args ...string) error { _, err := git(dir, args...); return err }
	if err := do(quiet, filepath.Join(d, "wt-conflict")); err == nil || must(origin, "rev-parse", "specs/v1") != specs {
		t.Fatalf("conflict ต้อง error และไม่ push: %v", err)
	}
	// uat มีอยู่แล้วแต่ specs มี commit ใหม่: ลบของเดิมแล้วตัดใหม่จาก specs
	run("uat", "v1")
	if must(origin, "rev-parse", "uat/v1") != must(origin, "rev-parse", "specs/v1") {
		t.Fatal("uat ที่ตามหลัง specs ต้องถูกตัดใหม่จาก specs")
	}

	// ไม่ลบถ้ามีคน push เข้า uat หลังเปิดดูแผน
	must(seed, "fetch", "-q", origin, "specs/v1")
	must(seed, "checkout", "-qB", "sp", "FETCH_HEAD")
	commit("specs2")
	must(seed, "push", "-q", "origin", "HEAD:specs/v1")
	must(svc, "fetch", "-q", "--prune", origin, "+refs/heads/*:refs/remotes/origin/*")
	_, do, err = plan(svc, "uat", "v1")
	if err != nil {
		t.Fatal(err)
	}
	must(seed, "push", "-q", "origin", "+HEAD~2:uat/v1") // คนอื่นขยับ uat (HEAD~1 = ที่เดิมของ uat)
	moved := must(origin, "rev-parse", "uat/v1")
	if err := do(quiet, ""); err == nil || must(origin, "rev-parse", "uat/v1") != moved {
		t.Fatalf("uat หลัง branch ขยับ ต้อง error และไม่ลบ: %v", err)
	}
	must(seed, "checkout", "-q", "dv")

	// stg ที่ specs ไม่มี commit ของตัวเอง = fast-forward ไม่ rebase
	run("stg", "v2")
	commit("d3")
	must(seed, "push", "-q", "origin", "HEAD:develop")
	must(svc, "fetch", "-q", "--prune", origin, "+refs/heads/*:refs/remotes/origin/*")
	if text, _, _ := plan(svc, "stg", "v2"); !strings.Contains(text, "fast-forward") {
		t.Fatalf("stg v2 ต้องเป็น fast-forward:\n%s", text)
	}
	run("stg", "v2")
	if !has("specs/v2", "d3") {
		t.Fatal("stg fast-forward: specs/v2 ไม่มี d3")
	}
}
