package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRepoCompliance はリポジトリ全体が archlint の全ルールを満たすことを確かめる。
// `go test ./...` の一部として実行される。
func TestRepoCompliance(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("go.mod not found at %s: %v", root, err)
	}

	repo, err := loadRepo(root)
	if err != nil {
		t.Fatalf("loadRepo: %v", err)
	}

	violations := runRules(repo, allRules())
	for _, v := range violations {
		t.Errorf("%s", v.String())
	}
}
