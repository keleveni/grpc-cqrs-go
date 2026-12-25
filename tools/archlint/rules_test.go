package main

import (
	"os"
	"path/filepath"
	"testing"
)

const testModule = "github.com/kodaikumatani/grpc-cqrs-go"

func buildTestRepo(t *testing.T, files map[string]string) *Repo {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+testModule+"\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	repo, err := loadRepo(dir)
	if err != nil {
		t.Fatalf("loadRepo: %v", err)
	}
	return repo
}

func findRule(t *testing.T, id string) Rule {
	t.Helper()
	for _, r := range allRules() {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("rule %q not found", id)
	return Rule{}
}

func assertViolations(t *testing.T, ruleID string, files map[string]string, wantCount int) {
	t.Helper()
	repo := buildTestRepo(t, files)
	rule := findRule(t, ruleID)
	got := rule.Check(repo)
	if len(got) != wantCount {
		t.Errorf("rule %s: got %d violations, want %d\nviolations: %v", ruleID, len(got), wantCount, got)
	}
}

func TestDepRules(t *testing.T) {
	t.Run("dep-command-query", func(t *testing.T) {
		assertViolations(t, "dep-command-query", map[string]string{
			"internal/app/recipe/command/cmd.go": `package command
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/query"
`,
			"internal/app/recipe/query/query.go": `package query
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/command"
`,
		}, 2)

		assertViolations(t, "dep-command-query", map[string]string{
			"internal/app/recipe/command/cmd.go": `package command
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/entity"
`,
		}, 0)
	})

	t.Run("dep-db-handler", func(t *testing.T) {
		assertViolations(t, "dep-db-handler", map[string]string{
			"internal/db/recipe/recipe.go": `package recipe
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe"
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/app"
`,
		}, 2)

		assertViolations(t, "dep-db-handler", map[string]string{
			"internal/db/recipe/recipe.go": `package recipe
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/command"
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/entity"
`,
		}, 0)
	})

	t.Run("dep-query-db", func(t *testing.T) {
		assertViolations(t, "dep-query-db", map[string]string{
			"internal/app/recipe/query/query.go": `package query
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/db/recipe"
`,
		}, 1)

		assertViolations(t, "dep-query-db", map[string]string{
			"internal/app/recipe/query/query.go": `package query
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/db/gen"
`,
		}, 0)
	})

	t.Run("dep-identity-handler-only", func(t *testing.T) {
		assertViolations(t, "dep-identity-handler-only", map[string]string{
			"internal/app/recipe/command/cmd.go": `package command
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/identity"
`,
			"internal/app/recipe/query/query.go": `package query
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/identity"
`,
			"internal/authz/check.go": `package authz
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/identity"
`,
			"internal/db/user/user.go": `package user
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/identity"
`,
		}, 4)

		assertViolations(t, "dep-identity-handler-only", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/identity"
`,
			"internal/interceptor/auth.go": `package interceptor
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/identity"
`,
		}, 0)
	})

	t.Run("dep-handler-db", func(t *testing.T) {
		assertViolations(t, "dep-handler-db", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/db/recipe"
`,
		}, 1)
		assertViolations(t, "dep-handler-db", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
import _ "github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/command"
`,
		}, 0)
	})

	t.Run("dep-entity-stdlib-only", func(t *testing.T) {
		assertViolations(t, "dep-entity-stdlib-only", map[string]string{
			"internal/app/recipe/entity/recipe.go": `package entity
import _ "github.com/cockroachdb/errors"
`,
		}, 1)
		assertViolations(t, "dep-entity-stdlib-only", map[string]string{
			"internal/app/recipe/entity/recipe.go": `package entity
import (
	_ "errors"
	_ "uuid"
)
`,
		}, 0)
	})

	t.Run("dep-stdlib-uuid", func(t *testing.T) {
		assertViolations(t, "dep-stdlib-uuid", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
import _ "github.com/google/uuid"
`,
		}, 1)
		assertViolations(t, "dep-stdlib-uuid", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
import _ "uuid"
`,
		}, 0)
	})

	t.Run("dep-no-validator", func(t *testing.T) {
		assertViolations(t, "dep-no-validator", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
import _ "github.com/go-playground/validator/v10"
`,
		}, 1)
	})
}

func TestEntityRules(t *testing.T) {
	t.Run("entity-private-fields", func(t *testing.T) {
		assertViolations(t, "entity-private-fields", map[string]string{
			"internal/app/recipe/entity/recipe.go": `package entity
type Recipe struct {
	Title string
	id    string
}
`,
		}, 1)

		assertViolations(t, "entity-private-fields", map[string]string{
			"internal/app/recipe/entity/recipe.go": `package entity
type Recipe struct {
	id    string
	title string
}
`,
		}, 0)
	})

	t.Run("entity-no-setters", func(t *testing.T) {
		assertViolations(t, "entity-no-setters", map[string]string{
			"internal/app/recipe/entity/recipe.go": `package entity
type Recipe struct{ title string }
func (r *Recipe) SetTitle(s string) { r.title = s }
`,
		}, 1)

		assertViolations(t, "entity-no-setters", map[string]string{
			"internal/app/recipe/entity/recipe.go": `package entity
type Recipe struct{ title string }
func (r *Recipe) Edit(s string) { r.title = s }
`,
		}, 0)
	})

	t.Run("entity-getters-after-struct", func(t *testing.T) {
		assertViolations(t, "entity-getters-after-struct", map[string]string{
			"internal/app/recipe/entity/recipe.go": `package entity
type Recipe struct{ title string }
func NewRecipe(t string) *Recipe { return &Recipe{title: t} }
func (r *Recipe) Title() string { return r.title }
`,
		}, 1)

		assertViolations(t, "entity-getters-after-struct", map[string]string{
			"internal/app/recipe/entity/recipe.go": `package entity
type Recipe struct{ title string }
func (r *Recipe) Title() string { return r.title }
func NewRecipe(t string) *Recipe { return &Recipe{title: t} }
func (r *Recipe) Edit(t string) { r.title = t }
`,
		}, 0)
	})

	t.Run("entity-no-timestamps", func(t *testing.T) {
		assertViolations(t, "entity-no-timestamps", map[string]string{
			"internal/app/recipe/entity/recipe.go": `package entity
import "time"
type Recipe struct {
	createdAt time.Time
	updatedAt string
}
`,
		}, 2)
	})

	t.Run("entity-value-object-immutable", func(t *testing.T) {
		assertViolations(t, "entity-value-object-immutable", map[string]string{
			"internal/app/recipe/entity/visibility.go": `package entity
type Visibility struct{ value string }
func (v Visibility) String() string { return v.value }
func (v *Visibility) Mutate(s string) { v.value = s }
`,
		}, 2) // コンストラクタ欠如 + ポインタレシーバ

		assertViolations(t, "entity-value-object-immutable", map[string]string{
			"internal/app/recipe/entity/visibility.go": `package entity
type Visibility struct{ value string }
func NewVisibility(s string) Visibility { return Visibility{value: s} }
func (v Visibility) String() string { return v.value }
`,
		}, 0)
	})

	t.Run("entity-one-type-per-file", func(t *testing.T) {
		assertViolations(t, "entity-one-type-per-file", map[string]string{
			"internal/app/recipe/entity/recipe.go": `package entity
type Recipe struct{ id string }
type Visibility struct{ value string }
`,
		}, 1)
	})
}

func TestErrorRules(t *testing.T) {
	t.Run("err-handler-use-grpcerr", func(t *testing.T) {
		assertViolations(t, "err-handler-use-grpcerr", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
import "google.golang.org/grpc/status"
func f() error { return status.Error(0, "bad") }
`,
		}, 2) // import + status.Error 呼び出し
	})

	t.Run("err-handler-no-cross-cutting", func(t *testing.T) {
		assertViolations(t, "err-handler-no-cross-cutting", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
func f(err error) {
	_ = authz.ErrPermissionDenied
	_ = identity.ErrUnauthenticated
	_ = codes.PermissionDenied
	_ = codes.Unauthenticated
}
`,
		}, 4)
	})

	t.Run("err-no-wrap-grpcerr", func(t *testing.T) {
		assertViolations(t, "err-no-wrap-grpcerr", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
import "fmt"
func f(err error) error {
	e := grpcerr.WithStatus(err, 0, "msg")
	_ = fmt.Errorf("wrap direct: %w", grpcerr.WithStatus(err, 0, "msg"))
	return fmt.Errorf("wrap var: %w", e)
}
`,
		}, 2)

		assertViolations(t, "err-no-wrap-grpcerr", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
func f(err error) error {
	return grpcerr.WithStatus(err, 0, "msg")
}
`,
		}, 0)
	})

	t.Run("err-usecase-doc", func(t *testing.T) {
		assertViolations(t, "err-usecase-doc", map[string]string{
			"internal/app/recipe/command/command.go": `package command
type Command struct{}
// UpdateRecipe はレシピを更新する。
func (c *Command) UpdateRecipe() error { return nil }
`,
		}, 1)

		assertViolations(t, "err-usecase-doc", map[string]string{
			"internal/app/recipe/command/command.go": `package command
type Command struct{}
// CreateRecipe はレシピを作成する。ドメインのエラーは返さない。
func (c *Command) CreateRecipe() error { return nil }
// UpdateRecipe はレシピを更新する。
// 返しうるエラー:
//   - authz.ErrPermissionDenied
func (c *Command) UpdateRecipe() error { return nil }
`,
		}, 0)
	})
}

func TestNamingRules(t *testing.T) {
	t.Run("naming-command-rpc-match", func(t *testing.T) {
		assertViolations(t, "naming-command-rpc-match", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
type handler struct{}
func (h *handler) CreateRecipe() {}
`,
			"internal/app/recipe/command/command.go": `package command
type Command struct{}
func (c *Command) Create() {}
`,
		}, 1)

		assertViolations(t, "naming-command-rpc-match", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
type handler struct{}
func (h *handler) CreateRecipe() {}
`,
			"internal/app/recipe/command/command.go": `package command
type Command struct{}
func (c *Command) CreateRecipe() {}
`,
		}, 0)
	})

	t.Run("naming-query-layout", func(t *testing.T) {
		assertViolations(t, "naming-query-layout", map[string]string{
			"internal/app/recipe/query/get.go": `package query
type Query struct{}
type GetRecipeResult struct {
	User struct{ Name string }
}
func (q *Query) GetRecipe() {}
`,
		}, 4) // 不正ファイル名 + Result の配置 + 無名 struct ネスト + Query メソッド配置

		assertViolations(t, "naming-query-layout", map[string]string{
			"internal/app/recipe/query/query.go": `package query
type Query struct{}
func (q *Query) GetRecipe() {}
`,
			"internal/app/recipe/query/result.go": `package query
type GetRecipeResult struct {
	ID       string
	UserName string
}
`,
		}, 0)
	})

	t.Run("naming-db-store", func(t *testing.T) {
		assertViolations(t, "naming-db-store", map[string]string{
			"internal/db/recipe/recipe.go": `package recipe
type commandStore struct{}
func NewCommand() {}
`,
		}, 2)

		assertViolations(t, "naming-db-store", map[string]string{
			"internal/db/recipe/recipe.go": `package recipe
type store struct{}
func NewStore() {}
`,
		}, 0)
	})

	t.Run("naming-handler-pb-conv", func(t *testing.T) {
		assertViolations(t, "naming-handler-pb-conv", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
func visibilityFromPb(v int) string { return "" }
`,
		}, 1)

		assertViolations(t, "naming-handler-pb-conv", map[string]string{
			"internal/app/recipe/handler.go": `package recipe
func visibilityFromPb(v int) string {
	switch v {
	default:
		return ""
	}
}
`,
		}, 0)
	})
}

func TestAuthzAndSQLRules(t *testing.T) {
	t.Run("authz-check-before-get", func(t *testing.T) {
		assertViolations(t, "authz-check-before-get", map[string]string{
			"internal/app/recipe/command/command.go": `package command
type Command struct{}
func (u *Command) UpdateRecipe() error {
	_, _ = u.storage.Get()
	_ = u.checker.CanEditRecipe()
	return nil
}
`,
		}, 1)

		// 権限確認をまったくしない Get* も違反にする
		assertViolations(t, "authz-check-before-get", map[string]string{
			"internal/app/recipe/command/command.go": `package command
type Command struct{}
func (u *Command) UpdateRecipe() error {
	_, _ = u.storage.Get()
	return nil
}
func (u *Command) ChangeVisibility() error {
	_, _ = u.storage.GetByID()
	return nil
}
`,
		}, 2)

		assertViolations(t, "authz-check-before-get", map[string]string{
			"internal/app/recipe/command/command.go": `package command
type Command struct{}
func (u *Command) UpdateRecipe() error {
	_ = u.checker.CanEditRecipe()
	_, _ = u.storage.Get()
	return nil
}
func (u *Command) CreateRecipe() error {
	return u.storage.CreateWithOwner()
}
`,
		}, 0)
	})

	t.Run("authz-no-relation-in-query", func(t *testing.T) {
		assertViolations(t, "authz-no-relation-in-query", map[string]string{
			"internal/app/recipe/query/query.go": `package query
func f() {
	_ = authz.RelOwner
	var _ authz.Storage
}
`,
		}, 2)
	})

	t.Run("authz-permission-via-checker", func(t *testing.T) {
		assertViolations(t, "authz-permission-via-checker", map[string]string{
			"internal/app/recipe/command/command.go": `package command
func f() error { return authz.ErrPermissionDenied }
`,
		}, 1)
	})

	t.Run("sql-no-relation-tuples-outside-tuple", func(t *testing.T) {
		assertViolations(t, "sql-no-relation-tuples-outside-tuple", map[string]string{
			"database/queries/recipe.sql": `
-- ここでは relation_tuples を参照しない（コメントは許可）
SELECT * FROM recipes r JOIN relation_tuples t ON t.object_id = r.id;
`,
			"database/queries/tuple.sql": `
SELECT * FROM relation_tuples;
`,
		}, 1)
	})

	t.Run("sql-update-column-scoped", func(t *testing.T) {
		assertViolations(t, "sql-update-column-scoped", map[string]string{
			"database/queries/recipe.sql": `
-- name: UpdateRecipeAll :exec
UPDATE recipes
SET title = $2, description = $3, visibility = $4, updated_at = now()
WHERE id = $1;
`,
		}, 1)

		assertViolations(t, "sql-update-column-scoped", map[string]string{
			"database/queries/recipe.sql": `
-- name: UpdateRecipeContent :exec
UPDATE recipes
SET title = $2, description = $3, updated_at = now()
WHERE id = $1;

-- name: UpdateRecipeVisibility :exec
UPDATE recipes
SET visibility = $2, updated_at = now()
WHERE id = $1;
`,
		}, 0)
	})
}

func TestAllRulesHaveTests(t *testing.T) {
	// ルール一覧が空でないことと ID 重複がないことを検証する
	seen := map[string]bool{}
	for _, r := range allRules() {
		if r.ID == "" {
			t.Error("empty rule ID")
		}
		if seen[r.ID] {
			t.Errorf("duplicate rule ID: %s", r.ID)
		}
		seen[r.ID] = true
	}
}
