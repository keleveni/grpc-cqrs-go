package main

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Violation はコーディング規則違反を 1 件表す。
type Violation struct {
	Rule    string
	File    string
	Line    int
	Message string
}

func (v Violation) String() string {
	if v.Line > 0 {
		return fmt.Sprintf("%s:%d: [%s] %s", v.File, v.Line, v.Rule, v.Message)
	}
	return fmt.Sprintf("%s: [%s] %s", v.File, v.Rule, v.Message)
}

// Rule は 1 つのコーディング規則を表す。
type Rule struct {
	ID      string
	Summary string
	Check   func(repo *Repo) []Violation
}

// GoFile はパース済みの Go ソースファイル。
type GoFile struct {
	RelPath string // スラッシュ区切りのリポジトリ相対パス
	IsTest  bool
	AST     *ast.File
}

// SQLFile は database/queries 配下の SQL ファイル。
type SQLFile struct {
	RelPath string
	Content string
}

// Repo は解析対象リポジトリのスナップショット。
type Repo struct {
	Root       string
	ModulePath string
	Fset       *token.FileSet
	GoFiles    []*GoFile
	SQLFiles   []*SQLFile
}

func allRules() []Rule {
	var rules []Rule
	rules = append(rules, depRules()...)
	rules = append(rules, entityRules()...)
	rules = append(rules, errorRules()...)
	rules = append(rules, namingRules()...)
	rules = append(rules, authzAndSQLRules()...)
	return rules
}

func runRules(repo *Repo, rules []Rule) []Violation {
	var out []Violation
	for _, r := range rules {
		out = append(out, r.Check(repo)...)
	}
	return out
}

func loadRepo(root string) (*Repo, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}

	modPath, err := readModulePath(filepath.Join(absRoot, "go.mod"))
	if err != nil {
		return nil, err
	}

	repo := &Repo{
		Root:       absRoot,
		ModulePath: modPath,
		Fset:       token.NewFileSet(),
	}

	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)

		if d.IsDir() {
			if shouldSkipDir(rel) {
				return filepath.SkipDir
			}
			return nil
		}

		switch {
		case strings.HasSuffix(rel, ".go"):
			if isExcludedGoPath(rel) {
				return nil
			}
			f, err := parser.ParseFile(repo.Fset, path, nil, parser.ParseComments)
			if err != nil {
				return fmt.Errorf("parse %s: %w", rel, err)
			}
			if isGeneratedGoFile(f) {
				return nil
			}
			repo.GoFiles = append(repo.GoFiles, &GoFile{
				RelPath: rel,
				IsTest:  strings.HasSuffix(rel, "_test.go"),
				AST:     f,
			})
		case strings.HasPrefix(rel, "database/queries/") && strings.HasSuffix(rel, ".sql"):
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			repo.SQLFiles = append(repo.SQLFiles, &SQLFile{
				RelPath: rel,
				Content: string(data),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return repo, nil
}

func readModulePath(goModPath string) (string, error) {
	f, err := os.Open(goModPath)
	if err != nil {
		// テスト用の一時ディレクトリで go.mod が省略された場合のフォールバック
		if os.IsNotExist(err) {
			return "github.com/kodaikumatani/grpc-cqrs-go", nil
		}
		return "", err
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if after, ok := strings.CutPrefix(line, "module "); ok {
			return strings.TrimSpace(after), nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("module directive not found in %s", goModPath)
}

func shouldSkipDir(rel string) bool {
	if rel == "." {
		return false
	}
	base := filepath.Base(rel)
	if strings.HasPrefix(base, ".") || base == "vendor" || base == "node_modules" {
		return true
	}
	switch rel {
	case "pkg/pb", "internal/db/gen", "tools":
		return true
	}
	return false
}

func isExcludedGoPath(rel string) bool {
	return strings.HasPrefix(rel, "pkg/pb/") ||
		strings.HasPrefix(rel, "internal/db/gen/") ||
		strings.HasPrefix(rel, "tools/")
}

func isGeneratedGoFile(f *ast.File) bool {
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			if strings.Contains(c.Text, "Code generated") && strings.Contains(c.Text, "DO NOT EDIT") {
				return true
			}
		}
	}
	return false
}

func (r *Repo) lineOf(pos token.Pos) int {
	if !pos.IsValid() {
		return 0
	}
	return r.Fset.Position(pos).Line
}

func importPath(spec *ast.ImportSpec) string {
	s, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		return strings.Trim(spec.Path.Value, `"`)
	}
	return s
}

// isStdlibImport は標準ライブラリの import パスかどうかを判定する。
// Go の規約では最初のパス要素に '.' を含まないパッケージが標準ライブラリ。
func isStdlibImport(pkg string) bool {
	first, _, _ := strings.Cut(pkg, "/")
	return !strings.Contains(first, ".")
}

// appLayer は internal/app 配下のパスを (feature, layer) に分解する。
// 例:
//   - "internal/app/recipe/handler.go"        -> ("recipe", "handler", true)
//   - "internal/app/recipe/command/command.go" -> ("recipe", "command", true)
//   - "internal/app/recipe/query/query.go"     -> ("recipe", "query", true)
//   - "internal/app/recipe/entity/recipe.go"   -> ("recipe", "entity", true)
func appLayer(rel string) (feature, layer string, ok bool) {
	after, found := strings.CutPrefix(rel, "internal/app/")
	if !found {
		return "", "", false
	}
	parts := strings.Split(after, "/")
	if len(parts) < 2 {
		return "", "", false
	}
	feature = parts[0]
	if len(parts) == 2 {
		return feature, "handler", true
	}
	return feature, parts[1], true
}

func isInternalDBPath(rel string) bool {
	return strings.HasPrefix(rel, "internal/db/")
}

func isAuthzPath(rel string) bool {
	return strings.HasPrefix(rel, "internal/authz/")
}

// receiverTypeName はメソッドレシーバの型名とポインタかどうかを返す。
func receiverTypeName(fn *ast.FuncDecl) (name string, isPtr bool, ok bool) {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return "", false, false
	}
	t := fn.Recv.List[0].Type
	if star, ptr := t.(*ast.StarExpr); ptr {
		isPtr = true
		t = star.X
	}
	ident, ok := t.(*ast.Ident)
	if !ok {
		return "", false, false
	}
	return ident.Name, isPtr, true
}
