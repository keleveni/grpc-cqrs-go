# コーディング規則と Lint

このリポジトリで決めた設計方針・コーディング規則と、それを機械的に検査する lint の一覧です。
仕様レベルの不変条件（I1〜I10）については [spec.md](spec.md) を参照してください。

## 実行方法

lint は 2 層で構成しています。

1. **`golangci-lint`（[.golangci.yml](../.golangci.yml)）**: 標準の静的解析 + `depguard` によるパターンベースの依存検査
2. **`tools/archlint`（[../tools/archlint](../tools/archlint)）**: Go 標準ライブラリ（`go/parser`・`go/ast`）のみで実装したカスタム linter。`depguard` では表現しにくい層間の依存、エンティティのカプセル化、エラー処理規約、命名、認可・SQL の境界を検査

```bash
# golangci-lint（標準解析 + depguard）
golangci-lint run ./...

# カスタム linter（全 27 ルール）
go run ./tools/archlint

# mise タスクでまとめて実行
mise run lint

# ルール一覧の表示 / 特定ルールのみ実行
go run ./tools/archlint -list
go run ./tools/archlint -rule authz-check-before-get
```

> **テストとの連動**: `tools/archlint` にはリポジトリ全体を検査する `TestRepoCompliance` が含まれているため、`go test ./...` を流すだけでもカスタム lint の全ルールが自動的に検証されます。

---

## 1. 依存の向き・レイヤー境界（CQRS / Feature-first）

機能（`internal/app/<feature>`）ごとに `handler` / `command` / `query` / `entity` に分け、依存の向きを一方向に保ちます。
書き込み側の `app → db` 逆流は「`db` が `app` の `Storage` インターフェースを実装する」構造による import cycle 禁止でコンパイル時に防がれます。

| ルール ID | 検査手段 | 内容 | 理由 |
|---|---|---|---|
| `depguard: entity` | `golangci-lint` | `entity` は `pkg/pb` および `internal/**` に依存しない | ドメインモデルを通信方式・インフラから独立させる |
| `depguard: command` | `golangci-lint` | `command` は `pkg/pb`・`internal/db`・`internal/identity` に依存しない | 書き込み永続化は `Storage` 越しにし、pb や ctx の扱いは `handler` に閉じる |
| `depguard: query` | `golangci-lint` | `query` は `pkg/pb`・`internal/identity` に依存しない | 読み取りモデルを pb と認証伝播から分離する |
| `depguard: handler` | `golangci-lint` | `handler` は `internal/db`・`google.golang.org/grpc/status` に依存しない | DB アクセスは `command`/`query` 経由、エラー変換は `grpcerr` 経由に統一 |
| `depguard: authz` | `golangci-lint` | `authz` は `pkg/pb`・`internal/db`・`internal/app`・`internal/identity` に依存しない | 認可基盤を機能や永続化実装から独立させる |
| `depguard: db` | `golangci-lint` | `db` は `pkg/pb`・`internal/identity` に依存しない | 永続化層を通信方式・認証伝播から独立させる |
| `dep-command-query` | `archlint` | `command` ⇔ `query` の相互依存禁止 | CQRS の読み書き分離を保つ（機能追加しても設定変更不要） |
| `dep-db-handler` | `archlint` | `internal/db/**` は `internal/app` および `internal/app/<feature>` に依存しない | DB 層は `command`/`entity` のみを参照し、`handler` に依存しない |
| `dep-query-db` | `archlint` | `query` は `internal/db/gen` 以外の `internal/db/*` に依存しない | 薄い読み取り層として sqlc 生成コードのみ直接利用し、書き込みストアは使わない |
| `dep-identity-handler-only` | `archlint` / `depguard` | `internal/identity` を読むのは `handler` / `interceptor` のみ | 下層（`command`/`query`/`entity`/`authz`/`db`）は `userID string` を明示引数で受け取る |
| `dep-handler-db` | `archlint` / `depguard` | `handler` は `internal/db` に直接依存しない | ユースケース層を飛ばした DB アクセスを防ぐ |
| `dep-entity-stdlib-only` | `archlint` | `entity` は Go 標準ライブラリのみに依存する | 外部ライブラリ（`cockroachdb/errors` 等）への依存を排除し純粋に保つ |
| `dep-stdlib-uuid` | `archlint` / `depguard` | `github.com/google/uuid` を使わず Go 1.27 標準の `uuid` を使う | 標準パッケージへの統一・不要依存の削減 |
| `dep-no-validator` | `archlint` / `depguard` | `github.com/go-playground/validator` を使わない | 入力の形式検証は proto の `protovalidate` interceptor に一元化する |

---

## 2. エンティティ・値オブジェクトのカプセル化

対象: `internal/app/*/entity/*.go`（getter 配置は `internal/authz/model.go` の `Tuple` も対象）

| ルール ID | 検査手段 | 内容 | 理由 |
|---|---|---|---|
| `entity-private-fields` | `archlint` | struct のフィールドはすべて非公開にする | パッケージ外からの直接書き換えをコンパイル時に防ぐ |
| `entity-no-setters` | `archlint` | `SetXxx` のような setter を作らない | 状態変更は `Edit` や `ChangeVisibility` など業務の言葉のメソッドに集約する |
| `entity-getters-after-struct` | `archlint` | 単純な getter は struct 定義の直下にまとめる | エンティティの読み取り API を一目で把握できるようにする（`String()` は除外） |
| `entity-no-timestamps` | `archlint` | `createdAt` / `updatedAt` / `deletedAt` や `time.Time` を持たせない | タイムスタンプは DB（`DEFAULT` / `now()`）が管理する |
| `entity-value-object-immutable` | `archlint` | 公開 struct には `New<Type>` を用意し、値型（値オブジェクト）はポインタレシーバを持たない | 生成経路を検証付きコンストラクタに限定し、値オブジェクトの不変性を守る |
| `entity-one-type-per-file` | `archlint` | 1 ファイルにつき公開 struct は最大 1 つ（型ごとにファイルを分ける） | `recipe.go` / `visibility.go` / `user.go` のように見通しを保つ |

```go
// Good
type Recipe struct {
	id         uuid.UUID
	title      string
	visibility Visibility
}

func (r *Recipe) ID() uuid.UUID          { return r.id }
func (r *Recipe) Title() string          { return r.title }
func (r *Recipe) Visibility() Visibility { return r.visibility }

func NewRecipe(...) *Recipe { ... }

func (r *Recipe) Edit(title, description string) { ... }
```

```go
// Bad
type Recipe struct {
	Title     string    // NG: entity-private-fields
	CreatedAt time.Time // NG: entity-no-timestamps
}

func NewRecipe(...) *Recipe { ... }
func (r *Recipe) ID() uuid.UUID { return r.id } // NG: entity-getters-after-struct
func (r *Recipe) SetTitle(t string) { ... }     // NG: entity-no-setters
```

---

## 3. エラー処理・gRPC ステータス変換

| ルール ID | 検査手段 | 内容 | 理由 |
|---|---|---|---|
| `err-handler-use-grpcerr` | `archlint` / `depguard` | `handler` で `status.Error*` / `status.New*` を使わず `grpcerr.WithStatus` を使う | 内部 cause をログに残しつつ client には安全な文言だけを返すため |
| `err-handler-no-cross-cutting` | `archlint` | `handler` で `authz.ErrPermissionDenied` / `identity.ErrUnauthenticated` / `codes.PermissionDenied` / `codes.Unauthenticated` を扱わない | 横断エラーの変換は `ErrorHandlingUnaryInterceptor` に一元化し、RPC ごとの変換漏れを防ぐ |
| `err-no-wrap-grpcerr` | `archlint` | `grpcerr.WithStatus` の結果を `fmt.Errorf("%w", ...)` でラップしない | `%w` で包むと `status.FromError` が元エラー全文を client に漏らしてしまう |
| `err-usecase-doc` | `archlint` | `Command` / `Query` の公開メソッドの doc コメントに「返しうるエラー」または「ドメインのエラーは返さない」を書く | `handler` からホバーするだけで変換すべきエラーが分かるようにする |

```go
// Good（handler）
if err := h.command.UpdateRecipe(ctx, userID, recipeID, in.GetTitle(), in.GetDescription()); err != nil {
	if errors.Is(err, entity.ErrRecipeNotFound) {
		return nil, grpcerr.WithStatus(err, codes.NotFound, msgRecipeNotFound)
	}
	return nil, err // authz.ErrPermissionDenied 等はそのまま interceptor に渡す
}

// Bad（handler）
if errors.Is(err, authz.ErrPermissionDenied) { // NG: err-handler-no-cross-cutting
	return nil, status.Error(codes.PermissionDenied, "denied") // NG: err-handler-use-grpcerr
}
return nil, fmt.Errorf("update: %w", grpcerr.WithStatus(err, codes.NotFound, msg)) // NG: err-no-wrap-grpcerr
```

---

## 4. 命名・ファイル構成

| ルール ID | 検査手段 | 内容 | 理由 |
|---|---|---|---|
| `naming-command-rpc-match` | `archlint` | `Command` / `Query` の公開メソッド名を `handler` の RPC 名に揃える | `CreateRecipe` / `UpdateRecipe` / `GetRecipe` のように層を跨いで検索・対応づけしやすくする |
| `naming-query-layout` | `archlint` | `query` は `query.go` にユースケース、`result.go` にフラットな `*Result` / `*Item` を置く（無名 struct でのネスト禁止） | 薄い読み取り層の構造を全機能で統一する |
| `naming-db-store` | `archlint` | `internal/db/<entity>/<entity>.go` は非公開の `type store struct` と `NewStore` に揃える | `db/recipe`, `db/user`, `db/tuple` の実装命名を統一する |
| `naming-handler-pb-conv` | `archlint` | `handler` の `xxxFromPb` / `xxxToPb` 変換関数は `switch` 文で書く | enum 変換を明示的にし、未定義値の取りこぼしを防ぐ |

---

## 5. 認可（ReBAC）・SQL の境界

| ルール ID | 検査手段 | 内容 | 理由 |
|---|---|---|---|
| `authz-check-before-get` | `archlint` | `Command` で `storage.Get*` を呼ぶ場合、それより前に `checker.Can*` を呼ぶ（権限確認が無い場合も違反） | **不変条件 I6**: 閲覧・操作権限のない人に「存在しないレシピ」と「権限のないレシピ」を区別させない |
| `authz-no-relation-in-query` | `archlint` | `query` は `authz.Rel*` / `authz.Storage` / `authz.Relation` を直接使わず `authz.Checker` を使う | どの relation がどの権限を与えるかの定義を `authz.permissionRelations` だけに閉じる |
| `authz-permission-via-checker` | `archlint` | `command` で `authz.ErrPermissionDenied` を直接返さない | 権限判定ロジックを `authz.Checker` に集約する |
| `sql-no-relation-tuples-outside-tuple` | `archlint` | `database/queries/tuple.sql` 以外の SQL から `relation_tuples` を参照しない | tuple の永続化・検索を `authz` に閉じ、機能 SQL との結合を防ぐ |
| `sql-update-column-scoped` | `archlint` | `recipes` の `UPDATE` で `title`/`description` と `visibility` を同じ文で更新しない | **不変条件 I8**: `UpdateRecipe` と `ChangeVisibility` の同時実行による書き戻し（lost update）を防ぐ |

---

## 新しいルールを追加するとき

1. 依存の向きだけで完結し、ワイルドカードで表現できる場合は [.golangci.yml](../.golangci.yml) の `depguard` に追加する
2. AST 検査・複数ファイル相関・SQL 検査・機能追加で設定を増やしたくない依存ルールは [../tools/archlint](../tools/archlint) に追加する
3. [../tools/archlint/rules_test.go](../tools/archlint/rules_test.go) に違反ケースと準拠ケースの両方のテストを追加する
4. このドキュメント（`docs/coding-conventions.md`）にルール ID・内容・理由を追記する
