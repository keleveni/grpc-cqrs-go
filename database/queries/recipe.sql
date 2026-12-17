-- name: CreateRecipe :exec
INSERT INTO recipes (id, user_id, title, description, visibility)
VALUES ($1, $2, $3, $4, $5);

-- name: GetRecipe :one
SELECT id, user_id, title, description, visibility
FROM recipes
WHERE id = $1;

-- 更新は列ごとに分ける。全列を書き戻すと、同時に走る別の更新を古い値で戻してしまう。
-- name: UpdateRecipeContent :exec
UPDATE recipes
SET title = $2, description = $3, updated_at = now()
WHERE id = $1;

-- name: UpdateRecipeVisibility :exec
UPDATE recipes
SET visibility = $2, updated_at = now()
WHERE id = $1;

-- 閲覧の条件（公開範囲ごとに必要な権限）は、この 2 つのクエリ（GetViewableRecipe / ListViewableRecipes）だけが持つ。
-- 2 つの WHERE の閲覧条件は同じにする（変えるときは両方直す）: public は誰でも / private は edit 権限（owner / editor）
-- ユーザーが権限を持つかどうかは authz が tuple から判定して渡す（ここでは relation_tuples を参照しない）。

-- name: GetViewableRecipe :one
-- 閲覧できるときだけレシピと作成者を返す（存在しない・閲覧できないときは行なし）。
-- can_edit は、ユーザーがこのレシピに edit 権限を持つか（authz が判定する）。
-- recipes.user_id は NOT NULL かつ users への外部キー（ON DELETE NO ACTION）なので、
-- INNER JOIN でレシピの行が落ちることはない。
SELECT r.id, r.user_id, r.title, r.description, r.visibility, r.created_at, r.updated_at,
       u.name AS user_name, u.email AS user_email
FROM recipes r
JOIN users u ON r.user_id = u.id
WHERE r.id = sqlc.arg('id')
  AND (r.visibility = 'public' OR sqlc.arg('can_edit')::bool);

-- name: ListViewableRecipes :many
-- 閲覧できるレシピを新しい順（id は UUIDv7 なので id の降順）に返す。
-- editable_ids は、ユーザーが edit 権限を持つレシピの id（authz が判定する）。
-- before より古いレシピだけを返す（最初のページは uuid の最大値を渡す）。
SELECT r.id, r.user_id, r.title, r.description, r.visibility, r.created_at, r.updated_at
FROM recipes r
WHERE r.id < sqlc.arg('before')
  AND (r.visibility = 'public' OR r.id = ANY(sqlc.arg('editable_ids')::uuid[]))
ORDER BY r.id DESC
LIMIT sqlc.arg('page_limit');
