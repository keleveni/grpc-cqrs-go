package command

import (
	"context"
	"uuid"

	"github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/entity"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/authz"
)

type Command struct {
	storage Storage
	tuple   authz.Storage
	users   Users
	checker authz.Checker
}

func NewCommand(
	storage Storage,
	tuple authz.Storage,
	users Users,
	checker authz.Checker,
) *Command {
	return &Command{
		storage: storage,
		tuple:   tuple,
		users:   users,
		checker: checker,
	}
}

// CreateRecipe は userID を owner とする private なレシピを作成する。
//
// レシピと owner の tuple は 1 つのトランザクションで書く（owner のいないレシピを残さない）。
// ドメインのエラーは返さない（永続化の失敗は想定外の内部エラー）。
func (u *Command) CreateRecipe(
	ctx context.Context,
	userID string,
	title,
	description string,
) (*entity.Recipe, error) {
	recipe := entity.NewRecipe(
		uuid.NewV7(),
		userID,
		title,
		description,
		entity.VisibilityPrivate,
	)

	tp := authz.NewTuple(
		uuid.New(),
		authz.ObjectRecipe,
		recipe.ID().String(),
		authz.RelOwner,
		userID,
	)

	if err := u.storage.CreateWithOwner(ctx, recipe, tp); err != nil {
		return nil, err
	}

	return recipe, nil
}

// UpdateRecipe はレシピの内容（タイトルと説明）を編集する。
// 編集できるのは edit 権限（editor / owner）を持つユーザー（公開範囲は関係ない）。
// 書くのは title と description だけで、同時に走る ChangeVisibility の結果を戻さない。
//
// 返しうるエラー（返す順）:
//   - authz.ErrPermissionDenied: 編集権限がない（レシピが存在しない場合もこちらになる）
//   - entity.ErrRecipeNotFound: 編集権限はあるがレシピが存在しない
func (u *Command) UpdateRecipe(
	ctx context.Context,
	userID string,
	id uuid.UUID,
	title, description string,
) error {
	if err := u.checker.CanEditRecipe(ctx, userID, id.String()); err != nil {
		return err
	}

	recipe, err := u.storage.Get(ctx, id)
	if err != nil {
		return err
	}

	recipe.Edit(title, description)

	return u.storage.UpdateContent(ctx, recipe)
}

// ChangeVisibility はレシピの公開範囲を変更する。manage 権限（owner）を持つユーザーだけが変更できる。
// 書くのは visibility だけで、同時に走る UpdateRecipe の結果を戻さない。
//
// 返しうるエラー:
//   - entity.ErrInvalidVisibility: visibility が公開範囲として不正
//   - authz.ErrPermissionDenied: manage 権限がない（レシピが存在しない場合もこちらになる）
//   - entity.ErrRecipeNotFound: manage 権限はあるがレシピが存在しない
func (u *Command) ChangeVisibility(
	ctx context.Context,
	userID string,
	id uuid.UUID,
	visibility string,
) error {
	v, err := entity.NewVisibility(visibility)
	if err != nil {
		return err
	}

	if err := u.checker.CanManageRecipe(ctx, userID, id.String()); err != nil {
		return err
	}

	recipe, err := u.storage.Get(ctx, id)
	if err != nil {
		return err
	}

	recipe.ChangeVisibility(v)

	return u.storage.UpdateVisibility(ctx, recipe)
}

// ShareRecipe はレシピを targetUserID に relation で共有する。共有できるのは owner だけ。
// 共有で渡せるのは editor だけで、owner は渡せない（owner はちょうど 1 人。変えるのは移譲だけ）。
// 相手は存在するユーザーで、まだこのレシピに何の relation も持たない人に限る（ユーザーごとの relation は高々 1 つ）。
//
// 返しうるエラー（返す順）:
//   - authz.ErrUnknownRelation: relation が共有で渡せる relation として不正（owner を含む）
//   - authz.ErrPermissionDenied: 共有権限がない（レシピが存在しない場合もこちらになる）
//   - entity.ErrRecipeNotFound: 共有権限はあるがレシピが存在しない
//   - entity.ErrTargetUserNotFound: 共有相手のユーザーが存在しない
//   - authz.ErrAlreadyExists: 共有相手がすでにこのレシピに relation を持つ
func (u *Command) ShareRecipe(
	ctx context.Context,
	userID string,
	id uuid.UUID,
	targetUserID string,
	relation string,
) error {
	rel, err := authz.NewShareableRelation(relation)
	if err != nil {
		return err
	}

	if err := u.checker.CanShareRecipe(ctx, userID, id.String()); err != nil {
		return err
	}

	recipe, err := u.storage.Get(ctx, id)
	if err != nil {
		return err
	}

	exists, err := u.users.Exists(ctx, targetUserID)
	if err != nil {
		return err
	}
	if !exists {
		return entity.ErrTargetUserNotFound
	}

	held, err := u.tuple.ListRelations(ctx, authz.ObjectRecipe, recipe.ID().String(), targetUserID)
	if err != nil {
		return err
	}
	if len(held) > 0 {
		return authz.ErrAlreadyExists
	}

	tp := authz.NewTuple(
		uuid.New(),
		authz.ObjectRecipe,
		recipe.ID().String(),
		rel,
		targetUserID,
	)

	return u.tuple.CreateTuple(ctx, tp)
}

// UnshareRecipe は targetUserID への共有（editor）を解除する。解除できるのは owner だけ。
// owner は外せない（owner を変えるのは TransferOwnership だけ）。
//
// 返しうるエラー（返す順）:
//   - authz.ErrPermissionDenied: 共有権限がない（レシピが存在しない場合もこちらになる）
//   - entity.ErrRecipeNotFound: 共有権限はあるがレシピが存在しない
//   - authz.ErrNotShared: 相手が editor ではない（共有されていない、または owner）
func (u *Command) UnshareRecipe(
	ctx context.Context,
	userID string,
	id uuid.UUID,
	targetUserID string,
) error {
	if err := u.checker.CanShareRecipe(ctx, userID, id.String()); err != nil {
		return err
	}

	recipe, err := u.storage.Get(ctx, id)
	if err != nil {
		return err
	}

	held, err := u.tuple.ListRelations(ctx, authz.ObjectRecipe, recipe.ID().String(), targetUserID)
	if err != nil {
		return err
	}

	for _, t := range held {
		if t.Relation() == authz.RelEditor {
			return u.tuple.DeleteTuple(ctx, t.ID())
		}
	}

	return authz.ErrNotShared
}

// TransferOwnership はレシピの owner を newOwnerUserID に移す。移せるのは owner だけ。
// 元の owner は editor になる。newOwnerUserID がもともと editor なら、その editor は owner に置き換わる。
// owner を移す書き込みは 1 つのトランザクション（途中で owner が 0 人にならない）。
//
// 返しうるエラー（返す順）:
//   - authz.ErrPermissionDenied: manage 権限がない（レシピが存在しない場合もこちらになる）
//   - entity.ErrRecipeNotFound: manage 権限はあるがレシピが存在しない
//   - entity.ErrTargetUserNotFound: 移譲先のユーザーが存在しない
//   - authz.ErrSameOwner: 移譲先が自分自身
func (u *Command) TransferOwnership(
	ctx context.Context,
	userID string,
	id uuid.UUID,
	newOwnerUserID string,
) error {
	if err := u.checker.CanManageRecipe(ctx, userID, id.String()); err != nil {
		return err
	}

	recipe, err := u.storage.Get(ctx, id)
	if err != nil {
		return err
	}

	exists, err := u.users.Exists(ctx, newOwnerUserID)
	if err != nil {
		return err
	}
	if !exists {
		return entity.ErrTargetUserNotFound
	}

	if newOwnerUserID == userID {
		return authz.ErrSameOwner
	}

	return u.tuple.TransferOwner(ctx, authz.ObjectRecipe, recipe.ID().String(), userID, newOwnerUserID)
}
