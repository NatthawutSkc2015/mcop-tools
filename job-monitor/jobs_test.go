package jobmonitor

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestDB: อ่าน .env แบบ godotenv (ตัด quote) · env prod บังคับ SSL · repo ที่ไม่มีตาราง jobs / env ที่ไม่มีไฟล์ ไม่ยอมต่อ
func TestDB(t *testing.T) {
	root := t.TempDir()
	mk := func(name string, jobs bool) string {
		dir := filepath.Join(root, name)
		os.MkdirAll(filepath.Join(dir, "database", "migrations"), 0o755)
		if jobs {
			os.WriteFile(filepath.Join(dir, "database", "migrations", "1_create_jobs_table.up.sql"), nil, 0o600)
		}
		os.WriteFile(filepath.Join(dir, ".env"), []byte("DATABASE_SQL__HOST=localhost\n"), 0o600)
		os.WriteFile(filepath.Join(dir, ".env.dev"), []byte("DATABASE_SQL__HOST=db.local\n"), 0o600)
		return dir
	}
	os.WriteFile(filepath.Join(mk("svc", true), ".env.sctp"), []byte("DATABASE_SQL__HOST=db.x\nDATABASE_SQL__PASSWORD='p@ss #1'\n"), 0o600)
	mk("nojobs", false)

	p, err := db(root, "svc", "sctp")
	if err != nil {
		t.Fatal(err)
	}
	if c := p.Config().ConnConfig; c.Host != "db.x" || c.Port != 5432 || c.Password != "p@ss #1" || c.TLSConfig == nil {
		t.Errorf("sctp = %s:%d %q tls=%v", c.Host, c.Port, c.Password, c.TLSConfig != nil)
	}
	if p, err := db(root, "svc", "dev"); err != nil || p.Config().ConnConfig.Host != "db.local" || p.Config().ConnConfig.TLSConfig != nil {
		t.Errorf("dev = %v", err)
	}
	for _, c := range [][2]string{{"svc", ""}, {"svc", "uat"}, {"svc", "../x"}, {"nojobs", "dev"}} { // "" = .env ไม่ให้เลือก
		if _, err := db(root, c[0], c[1]); err == nil {
			t.Errorf("db(%q, %q) ต้อง error", c[0], c[1])
		}
	}
	w := httptest.NewRecorder()
	Handler(root).ServeHTTP(w, httptest.NewRequest("GET", "/jobs/api/list?repo=svc&sort=x", nil))
	if w.Code != 400 {
		t.Errorf("sort=x = %d", w.Code)
	}
}
