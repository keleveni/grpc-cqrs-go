package main

import (
	"fmt"
	"strings"
)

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
		{
			ID:      "dep-identity-handler-only",
			Summary: "internal/identity への依存は handler / interceptor に閉じる",
			Check:   checkDepIdentityHandlerOnly,
		},
		{
			ID:      "dep-handler-db",
			Summary: "handler は internal/db に直接依存しない",
			Check:   checkDepHandlerDB,
		},
		{
			ID:      "dep-entity-stdlib-only",
			Summary: "entity は標準ライブラリ以外に依存しない",
			Check:   checkDepEntityStdlibOnly,
		},
		{
			ID:      "dep-stdlib-uuid",
			Summary: "UUID は Go 1.27 標準の uuid を使い github.com/google/uuid を使わない",
			Check:   checkDepStdlibUUID,
		},
		{
			ID:      "dep-no-validator",
			Summary: "入力検証は protovalidate に一元化し go-playground/validator を使わない",
			Check:   checkDepNoValidator,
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

func checkDepIdentityHandlerOnly(repo *Repo) []Violation {
	var out []Violation
	idRoot := repo.ModulePath + "/internal/identity"

	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, isApp := appLayer(f.RelPath)
		restricted := isInternalDBPath(f.RelPath) ||
			isAuthzPath(f.RelPath) ||
			(isApp && (layer == "command" || layer == "query" || layer == "entity"))
		if !restricted {
			continue
		}
		for _, imp := range f.AST.Imports {
			p := importPath(imp)
			if p == idRoot || strings.HasPrefix(p, idRoot+"/") {
				out = append(out, Violation{
					Rule:    "dep-identity-handler-only",
					File:    f.RelPath,
					Line:    repo.lineOf(imp.Pos()),
					Message: fmt.Sprintf("ctx から identity を読むのは handler の責務です（%s は禁止）", p),
				})
			}
		}
	}
	return out
}

func checkDepHandlerDB(repo *Repo) []Violation {
	var out []Violation
	dbRoot := repo.ModulePath + "/internal/db"

	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "handler" {
			continue
		}
		for _, imp := range f.AST.Imports {
			p := importPath(imp)
			if p == dbRoot || strings.HasPrefix(p, dbRoot+"/") {
				out = append(out, Violation{
					Rule:    "dep-handler-db",
					File:    f.RelPath,
					Line:    repo.lineOf(imp.Pos()),
					Message: fmt.Sprintf("handler は db (%s) に直接依存せず command / query 経由で使ってください", p),
				})
			}
		}
	}
	return out
}

func checkDepEntityStdlibOnly(repo *Repo) []Violation {
	var out []Violation

	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "entity" {
			continue
		}
		for _, imp := range f.AST.Imports {
			p := importPath(imp)
			if !isStdlibImport(p) {
				out = append(out, Violation{
					Rule:    "dep-entity-stdlib-only",
					File:    f.RelPath,
					Line:    repo.lineOf(imp.Pos()),
					Message: fmt.Sprintf("entity は標準ライブラリのみに依存してください（%s は禁止）", p),
				})
			}
		}
	}
	return out
}

func checkDepStdlibUUID(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		for _, imp := range f.AST.Imports {
			p := importPath(imp)
			if p == "github.com/google/uuid" || strings.HasPrefix(p, "github.com/google/uuid/") {
				out = append(out, Violation{
					Rule:    "dep-stdlib-uuid",
					File:    f.RelPath,
					Line:    repo.lineOf(imp.Pos()),
					Message: "github.com/google/uuid ではなく Go 1.27 標準の uuid パッケージを使ってください",
				})
			}
		}
	}
	return out
}

func checkDepNoValidator(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		for _, imp := range f.AST.Imports {
			p := importPath(imp)
			if strings.HasPrefix(p, "github.com/go-playground/validator") {
				out = append(out, Violation{
					Rule:    "dep-no-validator",
					File:    f.RelPath,
					Line:    repo.lineOf(imp.Pos()),
					Message: "入力の形式検証は proto の protovalidate に一元化してください",
				})
			}
		}
	}
	return out
}
