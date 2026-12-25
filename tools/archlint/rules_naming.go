package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"strings"
)

func namingRules() []Rule {
	return []Rule{
		{
			ID:      "naming-command-rpc-match",
			Summary: "Command / Query の公開メソッド名を handler の RPC 名に揃える",
			Check:   checkNamingCommandRPCMatch,
		},
		{
			ID:      "naming-query-layout",
			Summary: "query は query.go にユースケース、result.go にフラットな *Result を置く",
			Check:   checkNamingQueryLayout,
		},
		{
			ID:      "naming-db-store",
			Summary: "db/<entity>/<entity>.go は非公開 struct store と NewStore で統一する",
			Check:   checkNamingDBStore,
		},
		{
			ID:      "naming-handler-pb-conv",
			Summary: "handler の pb ⇔ ドメイン変換関数（FromPb / ToPb）は switch で書く",
			Check:   checkNamingHandlerPbConv,
		},
	}
}

func checkNamingCommandRPCMatch(repo *Repo) []Violation {
	var out []Violation

	handlerRPCs := map[string]map[string]bool{}
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		feature, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "handler" {
			continue
		}
		for _, decl := range f.AST.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || !ast.IsExported(fn.Name.Name) {
				continue
			}
			recvName, _, ok := receiverTypeName(fn)
			if !ok || recvName != "handler" {
				continue
			}
			if handlerRPCs[feature] == nil {
				handlerRPCs[feature] = map[string]bool{}
			}
			handlerRPCs[feature][fn.Name.Name] = true
		}
	}

	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		feature, layer, ok := appLayer(f.RelPath)
		if !ok || (layer != "command" && layer != "query") {
			continue
		}
		rpcs := handlerRPCs[feature]
		if len(rpcs) == 0 {
			continue
		}
		for _, decl := range f.AST.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || !ast.IsExported(fn.Name.Name) {
				continue
			}
			recvName, _, ok := receiverTypeName(fn)
			if !ok || (recvName != "Command" && recvName != "Query") {
				continue
			}
			if !rpcs[fn.Name.Name] {
				out = append(out, Violation{
					Rule:    "naming-command-rpc-match",
					File:    f.RelPath,
					Line:    repo.lineOf(fn.Pos()),
					Message: fmt.Sprintf("%s.%s は %s の handler RPC 名と一致させてください", recvName, fn.Name.Name, feature),
				})
			}
		}
	}
	return out
}

func checkNamingQueryLayout(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "query" {
			continue
		}
		base := filepath.Base(f.RelPath)
		if base != "query.go" && base != "result.go" && base != "wire.go" {
			out = append(out, Violation{
				Rule:    "naming-query-layout",
				File:    f.RelPath,
				Line:    1,
				Message: fmt.Sprintf("query のファイルは query.go / result.go にまとめてください（%s）", base),
			})
		}

		for _, decl := range f.AST.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok != token.TYPE {
					continue
				}
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					isResultOrItem := strings.HasSuffix(ts.Name.Name, "Result") || strings.HasSuffix(ts.Name.Name, "Item")
					if isResultOrItem && base != "result.go" {
						out = append(out, Violation{
							Rule:    "naming-query-layout",
							File:    f.RelPath,
							Line:    repo.lineOf(ts.Pos()),
							Message: fmt.Sprintf("読み取りモデル %s は result.go に置いてください", ts.Name.Name),
						})
					}
					if strings.HasSuffix(ts.Name.Name, "Result") && st.Fields != nil {
						for _, field := range st.Fields.List {
							if _, anonStruct := field.Type.(*ast.StructType); anonStruct {
								out = append(out, Violation{
									Rule:    "naming-query-layout",
									File:    f.RelPath,
									Line:    repo.lineOf(field.Pos()),
									Message: fmt.Sprintf("読み取りモデル %s は無名 struct でネストせずフラットにしてください", ts.Name.Name),
								})
							}
						}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil || !ast.IsExported(d.Name.Name) {
					continue
				}
				recvName, _, ok := receiverTypeName(d)
				if ok && recvName == "Query" && base != "query.go" {
					out = append(out, Violation{
						Rule:    "naming-query-layout",
						File:    f.RelPath,
						Line:    repo.lineOf(d.Pos()),
						Message: fmt.Sprintf("Query.%s は query.go に置いてください", d.Name.Name),
					})
				}
			}
		}
	}
	return out
}

func checkNamingDBStore(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest || !isInternalDBPath(f.RelPath) {
			continue
		}
		after, ok := strings.CutPrefix(f.RelPath, "internal/db/")
		if !ok {
			continue
		}
		parts := strings.Split(after, "/")
		if len(parts) != 2 {
			continue
		}
		pkgName, fileName := parts[0], parts[1]
		if pkgName == "gen" || fileName != pkgName+".go" {
			continue
		}

		hasStoreStruct := false
		hasNewStore := false
		for _, decl := range f.AST.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok != token.TYPE {
					continue
				}
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if ok && ts.Name.Name == "store" {
						if _, isStruct := ts.Type.(*ast.StructType); isStruct {
							hasStoreStruct = true
						}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name.Name == "NewStore" {
					hasNewStore = true
				}
			}
		}

		if !hasStoreStruct {
			out = append(out, Violation{
				Rule:    "naming-db-store",
				File:    f.RelPath,
				Line:    1,
				Message: "db 層のストア実装は非公開の type store struct にしてください",
			})
		}
		if !hasNewStore {
			out = append(out, Violation{
				Rule:    "naming-db-store",
				File:    f.RelPath,
				Line:    1,
				Message: "db 層のストアコンストラクタは NewStore にしてください",
			})
		}
	}
	return out
}

func checkNamingHandlerPbConv(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "handler" {
			continue
		}
		for _, decl := range f.AST.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil {
				continue
			}
			if !strings.HasSuffix(fn.Name.Name, "FromPb") && !strings.HasSuffix(fn.Name.Name, "ToPb") {
				continue
			}
			hasSwitch := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if _, ok := n.(*ast.SwitchStmt); ok {
					hasSwitch = true
					return false
				}
				return true
			})
			if !hasSwitch {
				out = append(out, Violation{
					Rule:    "naming-handler-pb-conv",
					File:    f.RelPath,
					Line:    repo.lineOf(fn.Pos()),
					Message: fmt.Sprintf("pb 変換関数 %s は switch 文で明示的に変換してください", fn.Name.Name),
				})
			}
		}
	}
	return out
}
