package main

import (
	"fmt"
	"strings"
)

// depRules は depguard では書けない依存ルールを返す。
// depguard の deny は import パスの前方一致なので、パスの途中に機能名（internal/app/<feature>/...）が
// 入るルールは書けない。それ以外の依存ルールは .golangci.yml の depguard に置く。
func depRules() []Rule {
	return []Rule{
		{
			ID:      "dep-command-query",
			Summary: "CQRS: command と query は互いに依存しない",
			Check:   checkDepCommandQuery,
		},
		{
			ID:      "dep-db-handler",
			Summary: "db 層は handler 層（internal/app/<feature>）に依存しない",
			Check:   checkDepDBHandler,
		},
		{
			ID:      "dep-query-db",
			Summary: "query は internal/db/gen 以外の internal/db/* に依存しない",
			Check:   checkDepQueryDB,
		},
	}
}

func checkDepCommandQuery(repo *Repo) []Violation {
	var out []Violation
	appPrefix := repo.ModulePath + "/internal/app/"

	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || (layer != "command" && layer != "query") {
			continue
		}

		for _, imp := range f.AST.Imports {
			p := importPath(imp)
			after, found := strings.CutPrefix(p, appPrefix)
			if !found {
				continue
			}
			parts := strings.Split(after, "/")
			if len(parts) < 2 {
				continue
			}
			targetLayer := parts[1]
			if layer == "command" && targetLayer == "query" {
				out = append(out, Violation{
					Rule:    "dep-command-query",
					File:    f.RelPath,
					Line:    repo.lineOf(imp.Pos()),
					Message: fmt.Sprintf("command は query パッケージ (%s) に依存できません", p),
				})
			}
			if layer == "query" && targetLayer == "command" {
				out = append(out, Violation{
					Rule:    "dep-command-query",
					File:    f.RelPath,
					Line:    repo.lineOf(imp.Pos()),
					Message: fmt.Sprintf("query は command パッケージ (%s) に依存できません", p),
				})
			}
		}
	}
	return out
}

func checkDepDBHandler(repo *Repo) []Violation {
	var out []Violation
	appRoot := repo.ModulePath + "/internal/app"
	appPrefix := appRoot + "/"

	for _, f := range repo.GoFiles {
		if f.IsTest || !isInternalDBPath(f.RelPath) {
			continue
		}
		for _, imp := range f.AST.Imports {
			p := importPath(imp)
			if p == appRoot {
				out = append(out, Violation{
					Rule:    "dep-db-handler",
					File:    f.RelPath,
					Line:    repo.lineOf(imp.Pos()),
					Message: fmt.Sprintf("db 層は app パッケージ (%s) に依存できません", p),
				})
				continue
			}
			if after, found := strings.CutPrefix(p, appPrefix); found {
				// internal/app/<feature> のみ禁止（command / entity は許可）
				if !strings.Contains(after, "/") {
					out = append(out, Violation{
						Rule:    "dep-db-handler",
						File:    f.RelPath,
						Line:    repo.lineOf(imp.Pos()),
						Message: fmt.Sprintf("db 層は handler 層 (%s) に依存できません", p),
					})
				}
			}
		}
	}
	return out
}

func checkDepQueryDB(repo *Repo) []Violation {
	var out []Violation
	dbRoot := repo.ModulePath + "/internal/db"
	dbGen := dbRoot + "/gen"

	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "query" {
			continue
		}
		for _, imp := range f.AST.Imports {
			p := importPath(imp)
			if p == dbRoot || (strings.HasPrefix(p, dbRoot+"/") && p != dbGen) {
				out = append(out, Violation{
					Rule:    "dep-query-db",
					File:    f.RelPath,
					Line:    repo.lineOf(imp.Pos()),
					Message: fmt.Sprintf("query は internal/db/gen 以外の DB パッケージ (%s) に依存できません", p),
				})
			}
		}
	}
	return out
}
