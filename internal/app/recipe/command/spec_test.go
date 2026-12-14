package command

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/entity"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/authz"
)

// このファイルは docs/spec.md の不変条件を、command 層のフェイクで確かめるテスト。
// DB の振る舞い（トランザクション、列ごとの UPDATE の SQL）はフェイクの契約として置いているだけで、
// DB そのものは確かめていない。

// memRecipes は recipes テーブルの代わり。DB と同じく、読むたびに別のコピーを返す。
type memRecipes struct {
	rows     map[uuid.UUID]entity.Recipe
	tuples   *memTuples
	afterGet func() // Get が値を読んだ直後（返す前）に走る。並行して別の操作が割り込む場面を作る
}

func newMemRecipes(tuples *memTuples) *memRecipes {
	return &memRecipes{rows: map[uuid.UUID]entity.Recipe{}, tuples: tuples}
}

// CreateWithOwner は recipe と tuple を 1 つのトランザクションで書く契約を、
// 「tuple が書けなければ recipe も残さない」で表す。
func (m *memRecipes) CreateWithOwner(ctx context.Context, r *entity.Recipe, owner *authz.Tuple) error {
	if err := m.tuples.CreateTuple(ctx, owner); err != nil {
		return err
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

// UpdateContent は UPDATE recipes SET title, description と同じく、その 2 列だけを書く。
func (m *memRecipes) UpdateContent(_ context.Context, r *entity.Recipe) error {
	row := m.rows[r.ID()]
	row.Edit(r.Title(), r.Description())
	m.rows[r.ID()] = row
	return nil
}

// UpdateVisibility は UPDATE recipes SET visibility と同じく、その列だけを書く。
func (m *memRecipes) UpdateVisibility(_ context.Context, r *entity.Recipe) error {
	row := m.rows[r.ID()]
	row.ChangeVisibility(r.Visibility())
	m.rows[r.ID()] = row
	return nil
}

// memTuples は relation_tuples テーブルの代わり。(object, relation, user) の一意制約を持つ。
type memTuples struct {
	rows        []*authz.Tuple
	createErr   error
	transferErr error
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

func (m *memTuples) DeleteTuple(_ context.Context, id uuid.UUID) error {
	for i, x := range m.rows {
		if x.ID() == id {
			m.rows = append(m.rows[:i], m.rows[i+1:]...)
			return nil
		}
	}
	return nil
}

// TransferOwner は tuple.store.TransferOwner と同じ契約: from が owner でなければ何も変えずに PermissionDenied。
// 変えるときは、from の owner と to の tuple を消して、to を owner、from を editor にする。
func (m *memTuples) TransferOwner(_ context.Context, ot authz.ObjectType, objectID, from, to string) error {
	if m.transferErr != nil {
		return m.transferErr
	}
	isOwner := false
	for _, x := range m.rows {
		if x.ObjectID() == objectID && x.UserID() == from && x.Relation() == authz.RelOwner {
			isOwner = true
		}
	}
	if !isOwner {
		return authz.ErrPermissionDenied
	}
	kept := m.rows[:0:0]
	for _, x := range m.rows {
		if x.ObjectID() == objectID && (x.UserID() == to || (x.UserID() == from && x.Relation() == authz.RelOwner)) {
			continue
		}
		kept = append(kept, x)
	}
	m.rows = append(kept,
		authz.NewTuple(uuid.New(), ot, objectID, authz.RelOwner, to),
		authz.NewTuple(uuid.New(), ot, objectID, authz.RelEditor, from),
	)
	return nil
}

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

// memUsers は users テーブルの代わり。
type memUsers map[string]bool

func (m memUsers) Exists(_ context.Context, id string) (bool, error) { return m[id], nil }

func newTestCommand() (*Command, *memRecipes, *memTuples) {
	tuples := &memTuples{}
	recipes := newMemRecipes(tuples)
	users := memUsers{"alice": true, "bob": true, "mallory": true}
	return NewCommand(recipes, tuples, users, authz.NewChecker(tuples)), recipes, tuples
}

// I1: 共有では owner を渡せない。owner はちょうど 1 人のまま。
func TestSpec_I1_ShareCannotAddOwner(t *testing.T) {
	ctx := context.Background()
	c, _, tuples := newTestCommand()

	r, err := c.CreateRecipe(ctx, "alice", "t", "d")
	if err != nil {
		t.Fatal(err)
	}

	if err := c.ShareRecipe(ctx, "alice", r.ID(), "bob", "owner"); !errors.Is(err, authz.ErrUnknownRelation) {
		t.Fatalf("want ErrUnknownRelation, got %v", err)
	}
	if got := tuples.owners(r.ID().String()); len(got) != 1 || got[0] != "alice" {
		t.Fatalf("owner は alice だけのはず。got %v", got)
	}
}

// I1（別の形）: すでにロールを持つ人（owner 自身を含む）には共有できない。ユーザーごとのロールは高々 1 つ。
func TestSpec_I1_ShareRejectsUserWhoAlreadyHasRole(t *testing.T) {
	ctx := context.Background()
	c, _, tuples := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")

	if err := c.ShareRecipe(ctx, "alice", r.ID(), "alice", "editor"); !errors.Is(err, authz.ErrAlreadyExists) {
		t.Fatalf("owner への共有は AlreadyExists のはず。got %v", err)
	}
	if err := c.ShareRecipe(ctx, "alice", r.ID(), "bob", "editor"); err != nil {
		t.Fatal(err)
	}
	if err := c.ShareRecipe(ctx, "alice", r.ID(), "bob", "editor"); !errors.Is(err, authz.ErrAlreadyExists) {
		t.Fatalf("二重共有は AlreadyExists のはず。got %v", err)
	}

	for _, u := range []string{"alice", "bob"} {
		rels, _ := tuples.ListRelations(ctx, authz.ObjectRecipe, r.ID().String(), u)
		if len(rels) != 1 {
			t.Fatalf("%s の relation は 1 つのはず。got %d", u, len(rels))
		}
	}
}

// I2: tuple の書き込みが失敗しても、owner のいないレシピは残らない。
func TestSpec_I2_CreateIsAtomic(t *testing.T) {
	ctx := context.Background()
	c, recipes, tuples := newTestCommand()
	tuples.createErr = errors.New("boom")

	if _, err := c.CreateRecipe(ctx, "alice", "t", "d"); err == nil {
		t.Fatal("tuple の失敗はエラーで返るはず")
	}

	if len(recipes.rows) != 0 {
		t.Fatalf("recipe は残らないはず。got %d", len(recipes.rows))
	}
}

// I6: 権限のない人には、存在しないレシピと権限のないレシピを区別できない（どの操作でも）。
func TestSpec_I6_NoOperationRevealsExistence(t *testing.T) {
	ctx := context.Background()
	c, _, _ := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")
	missing := uuid.New()

	ops := map[string]func(id uuid.UUID) error{
		"Update":           func(id uuid.UUID) error { return c.UpdateRecipe(ctx, "mallory", id, "x", "y") },
		"ChangeVisibility": func(id uuid.UUID) error { return c.ChangeVisibility(ctx, "mallory", id, "public") },
		"Share":            func(id uuid.UUID) error { return c.ShareRecipe(ctx, "mallory", id, "bob", "editor") },
	}
	for name, op := range ops {
		if err := op(r.ID()); !errors.Is(err, authz.ErrPermissionDenied) {
			t.Errorf("%s（存在する）: want PermissionDenied, got %v", name, err)
		}
		if err := op(missing); !errors.Is(err, authz.ErrPermissionDenied) {
			t.Errorf("%s（存在しない）: want PermissionDenied, got %v", name, err)
		}
	}
}

// I8: UpdateRecipe の読み取りと書き込みの間に ChangeVisibility が入っても、公開範囲は戻らない。
func TestSpec_I8_UpdateKeepsConcurrentVisibilityChange(t *testing.T) {
	ctx := context.Background()
	c, recipes, _ := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d") // private で作られる

	recipes.afterGet = func() {
		if err := c.ChangeVisibility(ctx, "alice", r.ID(), "public"); err != nil {
			t.Error(err)
		}
	}
	if err := c.UpdateRecipe(ctx, "alice", r.ID(), "new title", "new desc"); err != nil {
		t.Fatal(err)
	}

	got := recipes.rows[r.ID()]
	if got.Visibility() != entity.VisibilityPublic || got.Title() != "new title" {
		t.Fatalf("両方の変更が残るはず。got visibility=%v title=%q", got.Visibility(), got.Title())
	}
}

// I8（逆向き）: ChangeVisibility の読み取りと書き込みの間に UpdateRecipe が入っても、title は戻らない。
func TestSpec_I8_ChangeVisibilityKeepsConcurrentEdit(t *testing.T) {
	ctx := context.Background()
	c, recipes, _ := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "old", "old")

	recipes.afterGet = func() {
		if err := c.UpdateRecipe(ctx, "alice", r.ID(), "new", "new"); err != nil {
			t.Error(err)
		}
	}
	if err := c.ChangeVisibility(ctx, "alice", r.ID(), "public"); err != nil {
		t.Fatal(err)
	}

	got := recipes.rows[r.ID()]
	if got.Title() != "new" || got.Visibility() != entity.VisibilityPublic {
		t.Fatalf("両方の変更が残るはず。got visibility=%v title=%q", got.Visibility(), got.Title())
	}
}

// I10: 存在しないユーザーには共有できない。
func TestSpec_I10_ShareToNonexistentUser(t *testing.T) {
	ctx := context.Background()
	c, _, tuples := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")
	if err := c.ShareRecipe(ctx, "alice", r.ID(), "no-such-user", "editor"); !errors.Is(err, entity.ErrTargetUserNotFound) {
		t.Fatalf("want ErrTargetUserNotFound, got %v", err)
	}

	rels, _ := tuples.ListRelations(ctx, authz.ObjectRecipe, r.ID().String(), "no-such-user")
	if len(rels) != 0 {
		t.Fatalf("tuple は作られないはず。got %d", len(rels))
	}
}

// 共有した editor は編集できるが、共有・公開範囲の変更はできない（I5）。
func TestSpec_I5_EditorCanEditButNotShareOrManage(t *testing.T) {
	ctx := context.Background()
	c, _, _ := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")
	if err := c.ShareRecipe(ctx, "alice", r.ID(), "bob", "editor"); err != nil {
		t.Fatal(err)
	}

	if err := c.UpdateRecipe(ctx, "bob", r.ID(), "x", "y"); err != nil {
		t.Fatalf("editor は編集できるはず。got %v", err)
	}
	if err := c.ShareRecipe(ctx, "bob", r.ID(), "mallory", "editor"); !errors.Is(err, authz.ErrPermissionDenied) {
		t.Fatalf("editor は共有できないはず。got %v", err)
	}
	if err := c.ChangeVisibility(ctx, "bob", r.ID(), "public"); !errors.Is(err, authz.ErrPermissionDenied) {
		t.Fatalf("editor は公開範囲を変えられないはず。got %v", err)
	}
}

// relationOf は user がレシピに持つ relation を返す（持たなければ空）。1 つより多ければ "multiple"。
func relationOf(t *memTuples, recipe, user string) string {
	var out []string
	for _, x := range t.rows {
		if x.ObjectID() == recipe && x.UserID() == user {
			out = append(out, x.Relation().String())
		}
	}
	switch len(out) {
	case 0:
		return ""
	case 1:
		return out[0]
	default:
		return "multiple"
	}
}

// 解除: editor を外せる。外した人は編集できなくなる。owner は外せない。
func TestSpec_Unshare(t *testing.T) {
	ctx := context.Background()
	c, _, tuples := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")
	id := r.ID().String()
	if err := c.ShareRecipe(ctx, "alice", r.ID(), "bob", "editor"); err != nil {
		t.Fatal(err)
	}

	if err := c.UnshareRecipe(ctx, "bob", r.ID(), "alice"); !errors.Is(err, authz.ErrPermissionDenied) {
		t.Fatalf("editor は解除できないはず。got %v", err)
	}
	if err := c.UnshareRecipe(ctx, "alice", r.ID(), "alice"); !errors.Is(err, authz.ErrNotShared) {
		t.Fatalf("owner は外せないはず。got %v", err)
	}
	if relationOf(tuples, id, "alice") != "owner" {
		t.Fatal("owner の tuple は残るはず")
	}

	if err := c.UnshareRecipe(ctx, "alice", r.ID(), "bob"); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateRecipe(ctx, "bob", r.ID(), "x", "y"); !errors.Is(err, authz.ErrPermissionDenied) {
		t.Fatalf("解除後は編集できないはず。got %v", err)
	}
	if err := c.UnshareRecipe(ctx, "alice", r.ID(), "bob"); !errors.Is(err, authz.ErrNotShared) {
		t.Fatalf("解除済みは NotShared のはず。got %v", err)
	}
	if err := c.UnshareRecipe(ctx, "mallory", uuid.New(), "bob"); !errors.Is(err, authz.ErrPermissionDenied) {
		t.Fatalf("存在しないレシピは権限なしと区別できないはず。got %v", err)
	}
}

// 移譲: owner はちょうど 1 人のまま移り、元の owner は editor になる。
func TestSpec_Transfer(t *testing.T) {
	ctx := context.Background()
	c, _, tuples := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")
	id := r.ID().String()

	// bob がもともと editor でも、owner に置き換わる（tuple は 1 つのまま）
	if err := c.ShareRecipe(ctx, "alice", r.ID(), "bob", "editor"); err != nil {
		t.Fatal(err)
	}
	if err := c.TransferOwnership(ctx, "alice", r.ID(), "bob"); err != nil {
		t.Fatal(err)
	}

	if got := tuples.owners(id); len(got) != 1 || got[0] != "bob" {
		t.Fatalf("owner は bob だけのはず。got %v", got)
	}
	if got := relationOf(tuples, id, "alice"); got != "editor" {
		t.Fatalf("元の owner は editor のはず。got %q", got)
	}
	if got := relationOf(tuples, id, "bob"); got != "owner" {
		t.Fatalf("bob の relation は owner だけのはず。got %q", got)
	}

	// 元の owner は manage できなくなる
	if err := c.TransferOwnership(ctx, "alice", r.ID(), "mallory"); !errors.Is(err, authz.ErrPermissionDenied) {
		t.Fatalf("元の owner は移譲できないはず。got %v", err)
	}
	if err := c.ChangeVisibility(ctx, "alice", r.ID(), "public"); !errors.Is(err, authz.ErrPermissionDenied) {
		t.Fatalf("元の owner は公開範囲を変えられないはず。got %v", err)
	}
	// 作成者ではなくなっても、新しい owner は manage できる
	if err := c.ChangeVisibility(ctx, "bob", r.ID(), "public"); err != nil {
		t.Fatalf("新しい owner は公開範囲を変えられるはず。got %v", err)
	}
}

// 移譲のエラー: 権限・存在・移譲先。
func TestSpec_TransferErrors(t *testing.T) {
	ctx := context.Background()
	c, _, tuples := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")
	id := r.ID().String()
	_ = c.ShareRecipe(ctx, "alice", r.ID(), "bob", "editor")

	if err := c.TransferOwnership(ctx, "bob", r.ID(), "mallory"); !errors.Is(err, authz.ErrPermissionDenied) {
		t.Fatalf("editor は移譲できないはず。got %v", err)
	}
	if err := c.TransferOwnership(ctx, "alice", uuid.New(), "bob"); !errors.Is(err, authz.ErrPermissionDenied) {
		t.Fatalf("存在しないレシピは権限なしと区別できないはず。got %v", err)
	}
	if err := c.TransferOwnership(ctx, "alice", r.ID(), "no-such-user"); !errors.Is(err, entity.ErrTargetUserNotFound) {
		t.Fatalf("存在しないユーザーへは移譲できないはず。got %v", err)
	}
	if err := c.TransferOwnership(ctx, "alice", r.ID(), "alice"); !errors.Is(err, authz.ErrSameOwner) {
		t.Fatalf("自分への移譲は拒否のはず。got %v", err)
	}

	// 失敗しても owner は 1 人のまま変わらない
	if got := tuples.owners(id); len(got) != 1 || got[0] != "alice" {
		t.Fatalf("owner は alice のまま。got %v", got)
	}
}

// どの操作列のあとでも、owner はちょうど 1 人で、ユーザーごとの relation は高々 1 つ（I1）。
func TestSpec_I1_HoldsAcrossOperations(t *testing.T) {
	ctx := context.Background()
	c, _, tuples := newTestCommand()

	r, _ := c.CreateRecipe(ctx, "alice", "t", "d")
	id := r.ID().String()

	steps := []func(){
		func() { _ = c.ShareRecipe(ctx, "alice", r.ID(), "bob", "editor") },
		func() { _ = c.ShareRecipe(ctx, "alice", r.ID(), "bob", "owner") },
		func() { _ = c.TransferOwnership(ctx, "alice", r.ID(), "bob") },
		func() { _ = c.ShareRecipe(ctx, "bob", r.ID(), "mallory", "editor") },
		func() { _ = c.UnshareRecipe(ctx, "bob", r.ID(), "alice") },
		func() { _ = c.TransferOwnership(ctx, "bob", r.ID(), "mallory") },
		func() { _ = c.UnshareRecipe(ctx, "mallory", r.ID(), "bob") },
		func() { _ = c.TransferOwnership(ctx, "mallory", r.ID(), "alice") },
	}
	for i, step := range steps {
		step()
		if got := tuples.owners(id); len(got) != 1 {
			t.Fatalf("step %d: owner はちょうど 1 人のはず。got %v", i, got)
		}
		for _, u := range []string{"alice", "bob", "mallory"} {
			if relationOf(tuples, id, u) == "multiple" {
				t.Fatalf("step %d: %s の relation は高々 1 つのはず", i, u)
			}
		}
	}
}
