package db_test

// 実 Postgres に対する統合テスト。TEST_DATABASE_URL が無ければ skip する（CI を壊さない）。
// 例: TEST_DATABASE_URL='postgres://gcook:...@localhost:25432/gcook' go test ./internal/db/ -run Integration -count=1
// スキーマ（database/migrations）は適用済みであること。テストは毎回ランダムな id を使い、終わると消す。

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/entity"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/authz"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/db"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/db/gen"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/db/recipe"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/db/tuple"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/db/user"
)

func integrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL が未設定のため skip")
	}
	pool, closeFn, err := db.NewPool(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeFn)
	return pool
}

func newUser(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	id := "it-" + uuid.New().String()
	if err := gen.New(pool).CreateUser(context.Background(), gen.CreateUserParams{ID: id, Name: "n", Email: id + "@example.com"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM recipes WHERE user_id = $1`, id)
		_, _ = pool.Exec(context.Background(), `DELETE FROM relation_tuples WHERE user_id = $1`, id)
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id)
	})
	return id
}

func newRecipeWithOwner(t *testing.T, pool *pgxpool.Pool, owner string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	rec := entity.NewRecipe(id, owner, "t", "d", entity.VisibilityPrivate)
	own := authz.NewTuple(uuid.New(), authz.ObjectRecipe, id.String(), authz.RelOwner, owner)
	if err := recipe.NewStore(pool).CreateWithOwner(context.Background(), rec, own); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM relation_tuples WHERE object_id = $1`, id.String())
		_, _ = pool.Exec(context.Background(), `DELETE FROM recipes WHERE id = $1`, id)
	})
	return id
}

func relationsOf(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) map[string][]string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT relation, user_id FROM relation_tuples WHERE object_type='recipe' AND object_id=$1`, id.String())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	m := map[string][]string{}
	for rows.Next() {
		var rel, u string
		if err := rows.Scan(&rel, &u); err != nil {
			t.Fatal(err)
		}
		m[rel] = append(m[rel], u)
	}
	return m
}

func TestIntegration_CreateWithOwner_RollsBackRecipeWhenTupleFails(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	u := newUser(t, pool)

	// 同じ tuple id を先に入れておき、2 つ目の INSERT（tuple）を失敗させる
	dupID := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO relation_tuples (id, object_type, object_id, relation, user_id) VALUES ($1,'recipe','other','editor',$2)`, dupID, u); err != nil {
		t.Fatal(err)
	}

	id := uuid.New()
	rec := entity.NewRecipe(id, u, "t", "d", entity.VisibilityPrivate)
	own := authz.NewTuple(dupID, authz.ObjectRecipe, id.String(), authz.RelOwner, u)
	if err := recipe.NewStore(pool).CreateWithOwner(ctx, rec, own); err == nil {
		t.Fatal("tuple が衝突したのにエラーにならなかった")
	}
	if _, err := recipe.NewStore(pool).Get(ctx, id); !errors.Is(err, entity.ErrRecipeNotFound) {
		t.Fatalf("recipe が残っている: err=%v", err)
	}
}

func TestIntegration_CreateWithOwner_WritesBoth(t *testing.T) {
	pool := integrationPool(t)
	u := newUser(t, pool)
	id := newRecipeWithOwner(t, pool, u)
	if got := relationsOf(t, pool, id); len(got["owner"]) != 1 || got["owner"][0] != u {
		t.Fatalf("owner tuple: %v", got)
	}
}

func TestIntegration_TransferOwner(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	ts := tuple.NewStore(pool)

	t.Run("to が部外者", func(t *testing.T) {
		a, b := newUser(t, pool), newUser(t, pool)
		id := newRecipeWithOwner(t, pool, a)
		if err := ts.TransferOwner(ctx, authz.ObjectRecipe, id.String(), a, b); err != nil {
			t.Fatal(err)
		}
		got := relationsOf(t, pool, id)
		if len(got["owner"]) != 1 || got["owner"][0] != b || len(got["editor"]) != 1 || got["editor"][0] != a {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("to がもともと editor", func(t *testing.T) {
		a, b := newUser(t, pool), newUser(t, pool)
		id := newRecipeWithOwner(t, pool, a)
		if err := ts.CreateTuple(ctx, authz.NewTuple(uuid.New(), authz.ObjectRecipe, id.String(), authz.RelEditor, b)); err != nil {
			t.Fatal(err)
		}
		if err := ts.TransferOwner(ctx, authz.ObjectRecipe, id.String(), a, b); err != nil {
			t.Fatal(err)
		}
		got := relationsOf(t, pool, id)
		if len(got["owner"]) != 1 || got["owner"][0] != b || len(got["editor"]) != 1 || got["editor"][0] != a {
			t.Fatalf("got %v", got)
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM relation_tuples WHERE object_id=$1 AND user_id=$2`, id.String(), b).Scan(&n); err != nil || n != 1 {
			t.Fatalf("to の tuple は 1 つのはず: n=%d err=%v", n, err)
		}
	})

	t.Run("from が owner でない", func(t *testing.T) {
		a, b, c := newUser(t, pool), newUser(t, pool), newUser(t, pool)
		id := newRecipeWithOwner(t, pool, a)
		before := relationsOf(t, pool, id)
		if err := ts.TransferOwner(ctx, authz.ObjectRecipe, id.String(), b, c); !errors.Is(err, authz.ErrPermissionDenied) {
			t.Fatalf("err=%v", err)
		}
		after := relationsOf(t, pool, id)
		if len(after) != len(before) || after["owner"][0] != a || len(after["editor"]) != 0 {
			t.Fatalf("変わっている: %v -> %v", before, after)
		}
	})

	t.Run("同時の 2 つの移譲は片方だけ通る", func(t *testing.T) {
		for i := 0; i < 30; i++ {
			a, b, c := newUser(t, pool), newUser(t, pool), newUser(t, pool)
			id := newRecipeWithOwner(t, pool, a)
			errs := make([]error, 2)
			var wg sync.WaitGroup
			start := make(chan struct{})
			for j, to := range []string{b, c} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					errs[j] = ts.TransferOwner(ctx, authz.ObjectRecipe, id.String(), a, to)
				}()
			}
			close(start)
			wg.Wait()
			ok, denied := 0, 0
			for _, e := range errs {
				switch {
				case e == nil:
					ok++
				case errors.Is(e, authz.ErrPermissionDenied):
					denied++
				default:
					t.Fatalf("想定外のエラー: %v", e)
				}
			}
			if ok != 1 || denied != 1 {
				t.Fatalf("iter %d: ok=%d denied=%d", i, ok, denied)
			}
			if got := relationsOf(t, pool, id); len(got["owner"]) != 1 {
				t.Fatalf("iter %d: owner が 1 人でない: %v", i, got)
			}
		}
	})
}

func TestIntegration_ColumnWiseUpdates(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	rs := recipe.NewStore(pool)
	u := newUser(t, pool)
	id := newRecipeWithOwner(t, pool, u)

	for i := 0; i < 50; i++ {
		// 両方とも「更新前」の状態から作る（全列を書き戻す実装ならどちらかが戻る）
		stale, err := rs.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		content, _ := rs.Get(ctx, id)
		content.Edit("title", "desc")
		vis := stale
		want := entity.VisibilityPublic
		if i%2 == 1 {
			want = entity.VisibilityPrivate
		}
		visRec := entity.NewRecipe(vis.ID(), vis.UserID(), vis.Title(), vis.Description(), want)

		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _ = rs.UpdateContent(ctx, content) }()
		go func() { defer wg.Done(); _ = rs.UpdateVisibility(ctx, visRec) }()
		wg.Wait()

		got, err := rs.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Title() != "title" || got.Description() != "desc" || got.Visibility() != want {
			t.Fatalf("iter %d: %q %q %v (want vis %v)", i, got.Title(), got.Description(), got.Visibility(), want)
		}
		// 次の周回で content を変えて確認できるよう戻す
		_ = rs.UpdateContent(ctx, entity.NewRecipe(id, u, "t", "d", want))
	}
}

func TestIntegration_ExistsUser(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	ex := user.NewExistence(pool)
	u := newUser(t, pool)

	if ok, err := ex.Exists(ctx, u); err != nil || !ok {
		t.Fatalf("存在するユーザー: ok=%v err=%v", ok, err)
	}
	if ok, err := ex.Exists(ctx, "it-missing-"+uuid.New().String()); err != nil || ok {
		t.Fatalf("存在しないユーザー: ok=%v err=%v", ok, err)
	}
}
