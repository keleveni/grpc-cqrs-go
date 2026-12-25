package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"strings"
	"unicode"
)

func entityRules() []Rule {
	return []Rule{
		{
			ID:      "entity-private-fields",
			Summary: "entity の struct フィールドはすべて非公開にする",
			Check:   checkEntityPrivateFields,
		},
		{
			ID:      "entity-no-setters",
			Summary: "entity に SetXxx のような setter を作らない（業務語のメソッドを使う）",
			Check:   checkEntityNoSetters,
		},
		{
			ID:      "entity-getters-after-struct",
			Summary: "entity / Tuple の getter は struct 定義の直下にまとめる",
			Check:   checkEntityGettersAfterStruct,
		},
		{
			ID:      "entity-no-timestamps",
			Summary: "entity に DB 管理の timestamp（createdAt / updatedAt / time.Time）を持たせない",
			Check:   checkEntityNoTimestamps,
		},
		{
			ID:      "entity-value-object-immutable",
			Summary: "entity は NewXxx コンストラクタを持ち、値型（値オブジェクト）は変更メソッドを持たない",
			Check:   checkEntityValueObjectImmutable,
		},
		{
			ID:      "entity-one-type-per-file",
			Summary: "entity は型ごとにファイルを分ける（1 ファイルにつき公開 struct は最大 1 つ）",
			Check:   checkEntityOneTypePerFile,
		},
	}
}

func isEntityFile(f *GoFile) bool {
	if f.IsTest {
		return false
	}
	_, layer, ok := appLayer(f.RelPath)
	return ok && layer == "entity"
}

func checkEntityPrivateFields(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if !isEntityFile(f) {
			continue
		}
		for _, decl := range f.AST.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok || st.Fields == nil {
					continue
				}
				for _, field := range st.Fields.List {
					if len(field.Names) == 0 {
						// 埋め込みフィールドが公開型なら NG
						if name := embeddedTypeName(field.Type); ast.IsExported(name) {
							out = append(out, Violation{
								Rule:    "entity-private-fields",
								File:    f.RelPath,
								Line:    repo.lineOf(field.Pos()),
								Message: fmt.Sprintf("struct %s に公開埋め込みフィールド %s を持たせないでください", ts.Name.Name, name),
							})
						}
						continue
					}
					for _, name := range field.Names {
						if ast.IsExported(name.Name) {
							out = append(out, Violation{
								Rule:    "entity-private-fields",
								File:    f.RelPath,
								Line:    repo.lineOf(name.Pos()),
								Message: fmt.Sprintf("struct %s のフィールド %s は非公開にしてください", ts.Name.Name, name.Name),
							})
						}
					}
				}
			}
		}
	}
	return out
}

func embeddedTypeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return embeddedTypeName(e.X)
	case *ast.SelectorExpr:
		return e.Sel.Name
	default:
		return ""
	}
}

func checkEntityNoSetters(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if !isEntityFile(f) {
			continue
		}
		for _, decl := range f.AST.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil {
				continue
			}
			name := fn.Name.Name
			if strings.HasPrefix(name, "Set") && len(name) > 3 && unicode.IsUpper(rune(name[3])) {
				out = append(out, Violation{
					Rule:    "entity-no-setters",
					File:    f.RelPath,
					Line:    repo.lineOf(fn.Pos()),
					Message: fmt.Sprintf("setter (%s) は作らず、業務の言葉のメソッドにしてください", name),
				})
			}
		}
	}
	return out
}

func checkEntityGettersAfterStruct(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		if !isEntityFile(f) && f.RelPath != "internal/authz/model.go" {
			continue
		}

		// 型ごとに「struct 定義を見たか」「getter 以外の関数/メソッドを挟んだか」を追跡
		seenStruct := map[string]bool{}
		getterBlockClosed := map[string]bool{}

		for _, decl := range f.AST.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok == token.TYPE {
					for _, spec := range d.Specs {
						ts, ok := spec.(*ast.TypeSpec)
						if !ok {
							continue
						}
						if _, isStruct := ts.Type.(*ast.StructType); isStruct && ast.IsExported(ts.Name.Name) {
							seenStruct[ts.Name.Name] = true
						}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil {
					// New<Type> のようなコンストラクタが出たら、その型の getter ブロックは終了とみなす
					for typeName := range seenStruct {
						if d.Name.Name == "New"+typeName {
							getterBlockClosed[typeName] = true
						}
					}
					continue
				}
				recvName, _, ok := receiverTypeName(d)
				if !ok || !seenStruct[recvName] {
					continue
				}
				if isSimpleGetter(d) {
					if getterBlockClosed[recvName] {
						out = append(out, Violation{
							Rule:    "entity-getters-after-struct",
							File:    f.RelPath,
							Line:    repo.lineOf(d.Pos()),
							Message: fmt.Sprintf("getter %s.%s は struct %s の定義直下にまとめてください", recvName, d.Name.Name, recvName),
						})
					}
				} else {
					getterBlockClosed[recvName] = true
				}
			}
		}
	}
	return out
}

// isSimpleGetter は「引数なし・戻り値 1 つ・本体が return recv.field だけ」の getter かを判定する。
// fmt.Stringer の String() は除外する。
func isSimpleGetter(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) != 1 || fn.Body == nil {
		return false
	}
	if !ast.IsExported(fn.Name.Name) || fn.Name.Name == "String" {
		return false
	}
	if fn.Type.Params != nil && len(fn.Type.Params.List) > 0 {
		return false
	}
	if fn.Type.Results == nil || len(fn.Type.Results.List) != 1 {
		return false
	}
	if len(fn.Body.List) != 1 {
		return false
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	sel, ok := ret.Results[0].(*ast.SelectorExpr)
	if !ok {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	if len(fn.Recv.List[0].Names) != 1 {
		return false
	}
	return ident.Name == fn.Recv.List[0].Names[0].Name
}

func checkEntityNoTimestamps(repo *Repo) []Violation {
	var out []Violation
	forbiddenNames := map[string]bool{
		"createdat": true,
		"updatedat": true,
		"deletedat": true,
	}

	for _, f := range repo.GoFiles {
		if !isEntityFile(f) {
			continue
		}
		for _, decl := range f.AST.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok || st.Fields == nil {
					continue
				}
				for _, field := range st.Fields.List {
					if isTimeType(field.Type) {
						out = append(out, Violation{
							Rule:    "entity-no-timestamps",
							File:    f.RelPath,
							Line:    repo.lineOf(field.Pos()),
							Message: fmt.Sprintf("struct %s に time.Time フィールドを持たせないでください（timestamps は DB 管理）", ts.Name.Name),
						})
						continue
					}
					for _, name := range field.Names {
						if forbiddenNames[strings.ToLower(name.Name)] {
							out = append(out, Violation{
								Rule:    "entity-no-timestamps",
								File:    f.RelPath,
								Line:    repo.lineOf(name.Pos()),
								Message: fmt.Sprintf("struct %s に timestamp フィールド %s を持たせないでください（DB 管理）", ts.Name.Name, name.Name),
							})
						}
					}
				}
			}
		}
	}
	return out
}

func isTimeType(expr ast.Expr) bool {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "time" && sel.Sel.Name == "Time"
}

func checkEntityValueObjectImmutable(repo *Repo) []Violation {
	var out []Violation

	type pkgInfo struct {
		structs     map[string]struct{ file string; line int }
		ctors       map[string]bool
		valRecv     map[string]bool
		ptrRecvPos  map[string][]struct{ file string; line int; method string }
	}
	byPkg := map[string]*pkgInfo{}
	getPkg := func(dir string) *pkgInfo {
		if info, ok := byPkg[dir]; ok {
			return info
		}
		info := &pkgInfo{
			structs:    map[string]struct{ file string; line int }{},
			ctors:      map[string]bool{},
			valRecv:    map[string]bool{},
			ptrRecvPos: map[string][]struct{ file string; line int; method string }{},
		}
		byPkg[dir] = info
		return info
	}

	for _, f := range repo.GoFiles {
		if !isEntityFile(f) {
			continue
		}
		info := getPkg(filepath.Dir(f.RelPath))
		for _, decl := range f.AST.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok != token.TYPE {
					continue
				}
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok || !ast.IsExported(ts.Name.Name) {
						continue
					}
					if _, isStruct := ts.Type.(*ast.StructType); isStruct {
						info.structs[ts.Name.Name] = struct{ file string; line int }{f.RelPath, repo.lineOf(ts.Pos())}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil {
					if strings.HasPrefix(d.Name.Name, "New") {
						info.ctors[strings.TrimPrefix(d.Name.Name, "New")] = true
					}
					continue
				}
				recvName, isPtr, ok := receiverTypeName(d)
				if !ok {
					continue
				}
				if isPtr {
					info.ptrRecvPos[recvName] = append(info.ptrRecvPos[recvName], struct {
						file   string
						line   int
						method string
					}{f.RelPath, repo.lineOf(d.Pos()), d.Name.Name})
				} else {
					info.valRecv[recvName] = true
				}
			}
		}
	}

	for _, info := range byPkg {
		for typeName, pos := range info.structs {
			if !info.ctors[typeName] {
				out = append(out, Violation{
					Rule:    "entity-value-object-immutable",
					File:    pos.file,
					Line:    pos.line,
					Message: fmt.Sprintf("struct %s にはコンストラクタ New%s を用意してください", typeName, typeName),
				})
			}
			if info.valRecv[typeName] {
				for _, pm := range info.ptrRecvPos[typeName] {
					out = append(out, Violation{
						Rule:    "entity-value-object-immutable",
						File:    pm.file,
						Line:    pm.line,
						Message: fmt.Sprintf("値オブジェクト %s は immutable にし、ポインタレシーバのメソッド %s を持たせないでください", typeName, pm.method),
					})
				}
			}
		}
	}
	return out
}

func checkEntityOneTypePerFile(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if !isEntityFile(f) {
			continue
		}
		var exportedStructs []*ast.TypeSpec
		for _, decl := range f.AST.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok || !ast.IsExported(ts.Name.Name) {
					continue
				}
				if _, isStruct := ts.Type.(*ast.StructType); isStruct {
					exportedStructs = append(exportedStructs, ts)
				}
			}
		}
		if len(exportedStructs) > 1 {
			for _, ts := range exportedStructs[1:] {
				out = append(out, Violation{
					Rule:    "entity-one-type-per-file",
					File:    f.RelPath,
					Line:    repo.lineOf(ts.Pos()),
					Message: fmt.Sprintf("entity は型ごとにファイルを分けてください（%s は別ファイルに分離）", ts.Name.Name),
				})
			}
		}
	}
	return out
}
