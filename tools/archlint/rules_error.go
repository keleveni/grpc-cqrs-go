package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

func errorRules() []Rule {
	return []Rule{
		{
			ID:      "err-handler-use-grpcerr",
			Summary: "handler で status.Error* を使わず grpcerr.WithStatus を使う",
			Check:   checkErrHandlerUseGrpcerr,
		},
		{
			ID:      "err-handler-no-cross-cutting",
			Summary: "handler で横断エラー（PermissionDenied / Unauthenticated）を変換しない",
			Check:   checkErrHandlerNoCrossCutting,
		},
		{
			ID:      "err-no-wrap-grpcerr",
			Summary: "grpcerr.WithStatus のエラーを fmt.Errorf(\"%w\") でラップしない",
			Check:   checkErrNoWrapGrpcerr,
		},
		{
			ID:      "err-usecase-doc",
			Summary: "command / query の公開メソッドのドキュメントコメントに返しうるエラーを書く",
			Check:   checkErrUsecaseDoc,
		},
	}
}

func checkErrHandlerUseGrpcerr(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "handler" {
			continue
		}

		for _, imp := range f.AST.Imports {
			if importPath(imp) == "google.golang.org/grpc/status" {
				out = append(out, Violation{
					Rule:    "err-handler-use-grpcerr",
					File:    f.RelPath,
					Line:    repo.lineOf(imp.Pos()),
					Message: "handler では google.golang.org/grpc/status を直接使わず grpcerr.WithStatus を使ってください",
				})
			}
		}

		ast.Inspect(f.AST, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			if pkg.Name == "status" && (sel.Sel.Name == "Error" || sel.Sel.Name == "Errorf" || sel.Sel.Name == "New" || sel.Sel.Name == "Newf") {
				out = append(out, Violation{
					Rule:    "err-handler-use-grpcerr",
					File:    f.RelPath,
					Line:    repo.lineOf(call.Pos()),
					Message: fmt.Sprintf("handler では status.%s ではなく grpcerr.WithStatus を使ってください", sel.Sel.Name),
				})
			}
			return true
		})
	}
	return out
}

func checkErrHandlerNoCrossCutting(repo *Repo) []Violation {
	var out []Violation
	forbidden := map[string]string{
		"authz.ErrPermissionDenied":   "authz.ErrPermissionDenied の変換は ErrorHandlingUnaryInterceptor に集約されています",
		"identity.ErrUnauthenticated": "identity.ErrUnauthenticated の変換は ErrorHandlingUnaryInterceptor に集約されています",
		"codes.PermissionDenied":      "PermissionDenied の変換は ErrorHandlingUnaryInterceptor に集約されています",
		"codes.Unauthenticated":       "Unauthenticated の変換は ErrorHandlingUnaryInterceptor に集約されています",
	}

	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || layer != "handler" {
			continue
		}

		ast.Inspect(f.AST, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			key := pkg.Name + "." + sel.Sel.Name
			if msg, hit := forbidden[key]; hit {
				out = append(out, Violation{
					Rule:    "err-handler-no-cross-cutting",
					File:    f.RelPath,
					Line:    repo.lineOf(sel.Pos()),
					Message: msg,
				})
			}
			return true
		})
	}
	return out
}

func checkErrNoWrapGrpcerr(repo *Repo) []Violation {
	var out []Violation

	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		for _, decl := range f.AST.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			grpcErrVars := map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.AssignStmt:
					for i, rhs := range node.Rhs {
						if isGrpcerrWithStatusCall(rhs) && i < len(node.Lhs) {
							if id, ok := node.Lhs[i].(*ast.Ident); ok {
								grpcErrVars[id.Name] = true
							}
						}
					}
				case *ast.CallExpr:
					if !isFmtErrorfWithWrap(node) {
						return true
					}
					for _, arg := range node.Args[1:] {
						if isGrpcerrWithStatusCall(arg) {
							out = append(out, Violation{
								Rule:    "err-no-wrap-grpcerr",
								File:    f.RelPath,
								Line:    repo.lineOf(node.Pos()),
								Message: "grpcerr.WithStatus の戻り値を fmt.Errorf(\"%w\") でラップすると元エラーが client に漏れます",
							})
							return true
						}
						if id, ok := arg.(*ast.Ident); ok && grpcErrVars[id.Name] {
							out = append(out, Violation{
								Rule:    "err-no-wrap-grpcerr",
								File:    f.RelPath,
								Line:    repo.lineOf(node.Pos()),
								Message: fmt.Sprintf("grpcerr.WithStatus 由来の変数 %s を fmt.Errorf(\"%%w\") でラップしないでください", id.Name),
							})
							return true
						}
					}
				}
				return true
			})
		}
	}
	return out
}

func isGrpcerrWithStatusCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "grpcerr" && sel.Sel.Name == "WithStatus"
}

func isFmtErrorfWithWrap(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "fmt" || sel.Sel.Name != "Errorf" {
		return false
	}
	if len(call.Args) < 2 {
		return false
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	formatStr, err := strconv.Unquote(lit.Value)
	if err != nil {
		return false
	}
	return strings.Contains(formatStr, "%w")
}

func checkErrUsecaseDoc(repo *Repo) []Violation {
	var out []Violation
	for _, f := range repo.GoFiles {
		if f.IsTest {
			continue
		}
		_, layer, ok := appLayer(f.RelPath)
		if !ok || (layer != "command" && layer != "query") {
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
			doc := ""
			if fn.Doc != nil {
				doc = fn.Doc.Text()
			}
			if !strings.Contains(doc, "返しうるエラー") && !strings.Contains(doc, "ドメインのエラーは返さない") {
				out = append(out, Violation{
					Rule:    "err-usecase-doc",
					File:    f.RelPath,
					Line:    repo.lineOf(fn.Pos()),
					Message: fmt.Sprintf("%s.%s のドキュメントコメントに返しうるエラー（「返しうるエラー」または「ドメインのエラーは返さない」）を書いてください", recvName, fn.Name.Name),
				})
			}
		}
	}
	return out
}
