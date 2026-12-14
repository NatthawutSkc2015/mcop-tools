package mapreports

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSync: data.json จริงเข้ารูป encode พอดี · sync เขียนแถวใหม่ใต้หัวเดิม · ชีตไหนพัง = ไฟล์เดิมไม่ถูกแตะ
func TestSync(t *testing.T) {
	real, _ := os.ReadFile("data.json")
	var cur []sheet
	if err := json.Unmarshal(real, &cur); err != nil || !bytes.Equal(encode(cur), real) {
		t.Fatalf("data.json ไม่ตรงรูป encode (err %v)", err)
	}

	fe := t.TempDir() // repo FE ปลอม (clone จาก path ในเครื่องได้เหมือน URL)
	git := exec.Command("sh", "-c", "git init -q && git -c user.name=t -c user.email=t@t commit -q --allow-empty -m x")
	if git.Dir = fe; git.Run() != nil {
		t.Fatal("git init")
	}
	feURL = fe
	file := filepath.Join(t.TempDir(), "data.json")
	old := encode([]sheet{{"A", [][]string{{"ลำดับ", "Endpoint"}, {"1", "/old"}}}, {"B", [][]string{{"ลำดับ", "Endpoint"}}}})
	os.WriteFile(file, old, 0o644)

	analyze = func(_ context.Context, _ string, s sheet) ([][]string, error) {
		if s.Name == "B" {
			return nil, errors.New("boom")
		}
		return [][]string{{"1", "/x?a=1&b=2"}}, nil
	}
	if _, err := syncData(context.Background(), file); err == nil {
		t.Fatal("ชีต B พังแต่ sync ผ่าน")
	}
	if b, _ := os.ReadFile(file); !bytes.Equal(b, old) {
		t.Fatalf("sync พังแต่ไฟล์เปลี่ยน:\n%s", b)
	}

	analyze = func(_ context.Context, _ string, s sheet) ([][]string, error) { return [][]string{{"1", "/x?a=1&b=2"}}, nil }
	if _, err := syncData(context.Background(), file); err != nil {
		t.Fatal(err)
	}
	want := "[\n{\"name\": \"A\", \"rows\": [\n[\"ลำดับ\",\"Endpoint\"],\n[\"1\",\"/x?a=1&b=2\"]\n]},\n{\"name\": \"B\", \"rows\": [\n[\"ลำดับ\",\"Endpoint\"],\n[\"1\",\"/x?a=1&b=2\"]\n]}\n]\n"
	if b, _ := os.ReadFile(file); string(b) != want {
		t.Fatalf("data.json =\n%s", b)
	}
}
