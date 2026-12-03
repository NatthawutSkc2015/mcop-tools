package main

import (
	"os"
	"path/filepath"
	"slices"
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

func TestCleanEnv(t *testing.T) {
	t.Setenv("Path", `C:\Go\bin`)
	t.Setenv("DATABASE_SQL__HOST", "prod-db")
	if env := cleanEnv(); !slices.Contains(env, `Path=C:\Go\bin`) || slices.Contains(env, "DATABASE_SQL__HOST=prod-db") {
		t.Fatalf("cleanEnv() = %v", env)
	}
}
