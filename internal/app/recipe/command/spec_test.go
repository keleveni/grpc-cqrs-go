package command

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/entity"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/authz"
)

// このファイルは docs/spec.md の [破れ] が実際に起きるかを確かめる特性テスト。
// 「今のコードの振る舞い」を固定する。破れを直したらこのテストは落ちる（その時は仕様側を更新する）。

// memRecipes は recipes テーブルの代わり。DB と同じく、読むたびに別のコピーを返す。
type memRecipes struct {
	rows      map[uuid.UUID]entity.Recipe
	afterGet  func() // Get が値を読んだ直後（返す前）に走る。並行して別の操作が割り込む場面を作る
	createErr error
}

func newMemRecipes() *memRecipes { return &memRecipes{rows: map[uuid.UUID]entity.Recipe{}} }

func (m *memRecipes) Create(_ context.Context, r *entity.Recipe) error {
	if m.createErr != nil {
		return m.createErr
	}
	m.rows[r.ID()] = *r
	return nil
}

func (m *memRecipes) Get(_ context.Context, id uuid.UUID) (*entity.Recipe, error) {
	r, ok := m.rows[id]
	if !ok {
		return nil, entity.ErrRecipeNotFound
	}
	cp := r // 読んだ時点のコピー
	if m.afterGet != nil {
		hook := m.afterGet
		m.afterGet = nil
		hook()
	}
	return &cp, nil
}

// Update は UPDATE recipes SET title, description, visibility と同じく、全項目を書き戻す。
func (m *memRecipes) Update(_ context.Context, r *entity.Recipe) error {
	m.rows[r.ID()] = *r
	return nil
}

// memTuples は relation_tuples テーブルの代わり。(object, relation, user) の一意制約を持つ。
type memTuples struct {
	rows      []*authz.Tuple
	createErr error
}

func (m *memTuples) CreateTuple(_ context.Context, t *authz.Tuple) error {
	if m.createErr != nil {
		return m.createErr
	}
	for _, x := range m.rows {
		if x.ObjectID() == t.ObjectID() && x.Relation() == t.Relation() && x.UserID() == t.UserID() {
			return authz.ErrAlreadyExists
		}
	}
	m.rows = append(m.rows, t)
	return nil
}

func (m *memTuples) DeleteTuple(context.Context, uuid.UUID) error { return nil }

func (m *memTuples) ListRelations(
	_ context.Context, _ authz.ObjectType, objectID, userID string,
) ([]*authz.Tuple, error) {
	var out []*authz.Tuple
	for _, x := range m.rows {
		if x.ObjectID() == objectID && x.UserID() == userID {
			out = append(out, x)
		}
	}
	return out, nil
}

func (m *memTuples) ListObjectIDs(
	context.Context, authz.ObjectType, string, []authz.Relation,
) ([]string, error) {
	return nil, nil
}

func (m *memTuples) owners(objectID string) []string {
	var out []string
	for _, x := range m.rows {
		if x.ObjectID() == objectID && x.Relation() == authz.RelOwner {
			out = append(out, x.UserID())
		}
	}
	return out
}

func newTestCommand() (*Command, *memRecipes, *memTuples) {
	recipes := newMemRecipes()
	tuples := &memTuples{}
	return NewCommand(recipes, tuples, authz.NewChecker(tuples)), recipes, tuples
}

// I1: owner はちょうど 1 人、のはずが ShareRecipe(relation=owner) で増える。
func TestSpec_I1_ShareCanAddSecondOwner(t *testing.T) {
	ctx := context.Background()
	c, _, tuples := newTestCommand()

	r, err := c.CreateRecipe(ctx, "alice", "t", "d")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ShareRecipe(ctx, "alice", r.ID(), "bob", "owner"); err != nil {
		t.Fatalf("share as owner: %v", err)
	}

	if got := tuples.owners(r.ID().String()); len(got) != 2 {
		t.Fatalf("I1 が破れる想定: owner が 2 人になるはず。got %v", got)
	}
}

// I1（別の形）: 同じユーザーに editor と owner の両方が付く。
func TestSpec_I1_SameUserCanBeEditorAndOwner(t *testing.T) {
	ctx := context.Background()
	c, _, tuples := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")
	if err := c.ShareRecipe(ctx, "alice", r.ID(), "alice", "editor"); err != nil {
		t.Fatalf("share editor to self: %v", err)
	}

	rels, _ := tuples.ListRelations(ctx, authz.ObjectRecipe, r.ID().String(), "alice")
	if len(rels) != 2 {
		t.Fatalf("同じユーザーに relation が 2 つ付く想定。got %d", len(rels))
	}
}

// I2: tuple の書き込みが失敗すると、owner のいないレシピが残る。
func TestSpec_I2_CreateLeavesOwnerlessRecipe(t *testing.T) {
	ctx := context.Background()
	c, recipes, tuples := newTestCommand()
	tuples.createErr = errors.New("boom")

	if _, err := c.CreateRecipe(ctx, "alice", "t", "d"); err == nil {
		t.Fatal("tuple の失敗はエラーで返るはず")
	}

	if len(recipes.rows) != 1 {
		t.Fatalf("recipe が 1 件残る想定。got %d", len(recipes.rows))
	}
	for id := range recipes.rows {
		if got := tuples.owners(id.String()); len(got) != 0 {
			t.Fatalf("owner はいない想定。got %v", got)
		}
	}
}

// I6: UpdateRecipe は、存在しないレシピと権限のないレシピを区別できる（Share は区別できない）。
func TestSpec_I6_UpdateRevealsExistence(t *testing.T) {
	ctx := context.Background()
	c, _, _ := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")

	errExisting := c.UpdateRecipe(ctx, "mallory", r.ID(), "x", "y")
	errMissing := c.UpdateRecipe(ctx, "mallory", uuid.New(), "x", "y")
	if !errors.Is(errExisting, authz.ErrPermissionDenied) || !errors.Is(errMissing, entity.ErrRecipeNotFound) {
		t.Fatalf("Update は区別できる想定。existing=%v missing=%v", errExisting, errMissing)
	}

	shareExisting := c.ShareRecipe(ctx, "mallory", r.ID(), "m", "editor")
	shareMissing := c.ShareRecipe(ctx, "mallory", uuid.New(), "m", "editor")
	if !errors.Is(shareExisting, authz.ErrPermissionDenied) || !errors.Is(shareMissing, authz.ErrPermissionDenied) {
		t.Fatalf("Share は区別できない想定。existing=%v missing=%v", shareExisting, shareMissing)
	}
}

// I8: UpdateRecipe の読み取りと書き戻しの間に ChangeVisibility が入ると、公開範囲が古い値に戻る。
func TestSpec_I8_UpdateRevertsConcurrentVisibilityChange(t *testing.T) {
	ctx := context.Background()
	c, recipes, _ := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d") // private で作られる

	// Update が読んだ直後に、owner が public に変える
	recipes.afterGet = func() {
		if err := c.ChangeVisibility(ctx, "alice", r.ID(), "public"); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.UpdateRecipe(ctx, "alice", r.ID(), "new title", "new desc"); err != nil {
		t.Fatal(err)
	}

	got := recipes.rows[r.ID()]
	if got.Visibility() != entity.VisibilityPrivate {
		t.Fatalf("public が private に戻される想定。got %v", got.Visibility())
	}
}

// I8（逆向き）: ChangeVisibility の読み取りと書き戻しの間に UpdateRecipe が入ると、title が古い値に戻る。
func TestSpec_I8_ChangeVisibilityRevertsConcurrentEdit(t *testing.T) {
	ctx := context.Background()
	c, recipes, _ := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "old", "old")

	recipes.afterGet = func() {
		if err := c.UpdateRecipe(ctx, "alice", r.ID(), "new", "new"); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.ChangeVisibility(ctx, "alice", r.ID(), "public"); err != nil {
		t.Fatal(err)
	}

	if got := recipes.rows[r.ID()]; got.Title() != "old" {
		t.Fatalf("title が古い値に戻される想定。got %q", got.Title())
	}
}

// I10: 存在しないユーザーにも権限を付けられる（確かめていない）。
func TestSpec_I10_ShareToNonexistentUser(t *testing.T) {
	ctx := context.Background()
	c, _, _ := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")
	if err := c.ShareRecipe(ctx, "alice", r.ID(), "no-such-user", "editor"); err != nil {
		t.Fatalf("エラーにならない想定。got %v", err)
	}
}
