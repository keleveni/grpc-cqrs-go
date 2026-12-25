package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
)

func authzAndSQLRules() []Rule {
	return []Rule{
		{
			ID:      "authz-check-before-get",
			Summary: "不変条件 I6: command で権限確認（checker.Can*）を storage.Get* より先に行う",
			Check:   checkAuthzCheckBeforeGet,
		},
		{
			ID:      "authz-no-relation-in-query",
			Summary: "query は authz.Rel* や authz.Storage を直接扱わず authz.Checker を使う",
			Check:   checkAuthzNoRelationInQuery,
		},
		{
			ID:      "authz-permission-via-checker",
			Summary: "command は authz.ErrPermissionDenied を直接返さず authz.Checker に委譲する",
			Check:   checkAuthzPermissionViaChecker,
		},
		{
			ID:      "sql-no-relation-tuples-outside-tuple",
			Summary: "tuple.sql 以外の SQL から relation_tuples を参照しない",
			Check:   checkSQLNoRelationTuplesOutsideTuple,
		},
		{
			ID:      "sql-update-column-scoped",
			Summary: "不変条件 I8: recipes の UPDATE で content（title/description）と visibility を同時に更新しない",
			Check:   checkSQLUpdateColumnScoped,
		},
	}
}

func checkAuthzCheckBeforeGet(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "command" {
			continue
		}
		for _, decl := range f.AST.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Body == nil || !ast.IsExported(fn.Name.Name) {
				continue
			}
			recvName, _, ok := receiverTypeName(fn)
			if !ok || recvName != "Command" {
				continue
			}

			var firstCan token.Pos
			var firstGet token.Pos

			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				method := sel.Sel.Name
				if strings.HasPrefix(method, "Can") && isFieldNamed(sel.X, "checker") {
					if !firstCan.IsValid() || call.Pos() < firstCan {
						firstCan = call.Pos()
					}
				}
				// Get だけでなく GetByID のような Get* もレシピの有無を明かしうるので対象にする
				if strings.HasPrefix(method, "Get") && isFieldNamed(sel.X, "storage") {
					if !firstGet.IsValid() || call.Pos() < firstGet {
						firstGet = call.Pos()
					}
				}
				return true
			})

			// 権限確認がまったく無い場合も、Get の後にしか無い場合も I6 違反として扱う
			if firstGet.IsValid() && (!firstCan.IsValid() || firstGet < firstCan) {
				out = append(out, Violation{
					Rule:    "authz-check-before-get",
					File:    f.RelPath,
					Line:    repo.lineOf(firstGet),
					Message: fmt.Sprintf("%s.%s では不変条件 I6 に従い checker.Can* の権限確認を storage.Get* より先に行ってください", recvName, fn.Name.Name),
				})
			}
		}
	}
	return out
}

func isFieldNamed(expr ast.Expr, name string) bool {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name == name
	case *ast.SelectorExpr:
		return e.Sel.Name == name
	default:
		return false
	}
}

func checkAuthzNoRelationInQuery(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "query" {
			continue
		}
		ast.Inspect(f.AST, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "authz" {
				return true
			}
			name := sel.Sel.Name
			if strings.HasPrefix(name, "Rel") || name == "Storage" || name == "Relation" {
				out = append(out, Violation{
					Rule:    "authz-no-relation-in-query",
					File:    f.RelPath,
					Line:    repo.lineOf(sel.Pos()),
					Message: fmt.Sprintf("query は authz.%s を直接扱わず authz.Checker 経由で判定してください", name),
				})
			}
			return true
		})
	}
	return out
}

func checkAuthzPermissionViaChecker(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "command" {
			continue
		}
		ast.Inspect(f.AST, func(n ast.Node) bool {
			ret, ok := n.(*ast.ReturnStmt)
			if !ok {
				return true
			}
			for _, res := range ret.Results {
				sel, ok := res.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				pkg, ok := sel.X.(*ast.Ident)
				if ok && pkg.Name == "authz" && sel.Sel.Name == "ErrPermissionDenied" {
					out = append(out, Violation{
						Rule:    "authz-permission-via-checker",
						File:    f.RelPath,
						Line:    repo.lineOf(sel.Pos()),
						Message: "command で authz.ErrPermissionDenied を直接返さず authz.Checker に委譲してください",
					})
				}
			}
			return true
		})
	}
	return out
}

var (
	reRelationTuples = regexp.MustCompile(`(?i)\brelation_tuples\b`)
	reUpdateRecipes  = regexp.MustCompile(`(?is)\bupdate\s+recipes\s+set\s+(.*?)(?:\bwhere\b|\breturning\b|$)`)
	reSetColumn      = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*)\s*=`)
)

func checkSQLNoRelationTuplesOutsideTuple(repo *Repo) []Violation {
	var out []Violation
	for _, sf := range repo.SQLFiles {
		if filepath.Base(sf.RelPath) == "tuple.sql" {
			continue
		}
		stripped := stripSQLCommentsPreserveLines(sf.Content)
		lines := strings.Split(stripped, "\n")
		for idx, line := range lines {
			if reRelationTuples.MatchString(line) {
				out = append(out, Violation{
					Rule:    "sql-no-relation-tuples-outside-tuple",
					File:    sf.RelPath,
					Line:    idx + 1,
					Message: "tuple.sql 以外の SQL から relation_tuples を参照しないでください（tuple の扱いは authz に閉じる）",
				})
			}
		}
	}
	return out
}

func checkSQLUpdateColumnScoped(repo *Repo) []Violation {
	var out []Violation
	for _, sf := range repo.SQLFiles {
		stripped := stripSQLCommentsPreserveLines(sf.Content)
		// セミコロン単位で文を分割し、開始行を保持する
		offset := 0
		for _, stmt := range strings.Split(stripped, ";") {
			startLine := strings.Count(stripped[:offset], "\n") + 1
			offset += len(stmt) + 1

			m := reUpdateRecipes.FindStringSubmatchIndex(stmt)
			if m == nil {
				continue
			}
			setClause := stmt[m[2]:m[3]]
			hasContent := false
			hasVisibility := false
			for _, colMatch := range reSetColumn.FindAllStringSubmatch(setClause, -1) {
				switch strings.ToLower(colMatch[1]) {
				case "title", "description":
					hasContent = true
				case "visibility":
					hasVisibility = true
				}
			}
			if hasContent && hasVisibility {
				line := startLine + strings.Count(stmt[:m[0]], "\n")
				out = append(out, Violation{
					Rule:    "sql-update-column-scoped",
					File:    sf.RelPath,
					Line:    line,
					Message: "不変条件 I8: recipes の UPDATE で title/description と visibility を同時に更新せず、列ごとに SQL を分けてください",
				})
			}
		}
	}
	return out
}

// stripSQLCommentsPreserveLines は改行数を維持したまま SQL の -- コメントと /* */ コメントを空白に置換する。
func stripSQLCommentsPreserveLines(sql string) string {
	var b strings.Builder
	b.Grow(len(sql))
	n := len(sql)
	for i := 0; i < n; {
		if i+1 < n && sql[i] == '-' && sql[i+1] == '-' {
			for i < n && sql[i] != '\n' {
				b.WriteByte(' ')
				i++
			}
			continue
		}
		if i+1 < n && sql[i] == '/' && sql[i+1] == '*' {
			b.WriteString("  ")
			i += 2
			for i < n {
				if i+1 < n && sql[i] == '*' && sql[i+1] == '/' {
					b.WriteString("  ")
					i += 2
					break
				}
				if sql[i] == '\n' {
					b.WriteByte('\n')
				} else {
					b.WriteByte(' ')
				}
				i++
			}
			continue
		}
		b.WriteByte(sql[i])
		i++
	}
	return b.String()
}
