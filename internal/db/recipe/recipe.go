package recipe

import (
	"context"
	"errors"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/command"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/entity"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/authz"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/db/gen"
)

// store は recipe の command.Storage 実装。
type store struct {
	pool    *pgxpool.Pool
	queries *gen.Queries
}

func NewStore(pool *pgxpool.Pool) command.Storage {
	return &store{pool: pool, queries: gen.New(pool)}
}

func (s *store) CreateWithOwner(ctx context.Context, rec *entity.Recipe, owner *authz.Tuple) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }() // Commit 済みなら何もしない

	q := s.queries.WithTx(tx)

	if err := q.CreateRecipe(ctx, gen.CreateRecipeParams{
		ID:          rec.ID(),
		UserID:      rec.UserID(),
		Title:       rec.Title(),
		Description: rec.Description(),
		Visibility:  gen.Visibility(rec.Visibility().String()),
	}); err != nil {
		return err
	}

	if err := q.CreateTuple(ctx, gen.CreateTupleParams{
		ID:         owner.ID(),
		ObjectType: owner.ObjectType().String(),
		ObjectID:   owner.ObjectID(),
		Relation:   owner.Relation().String(),
		UserID:     owner.UserID(),
	}); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func (s *store) Get(ctx context.Context, id uuid.UUID) (*entity.Recipe, error) {
	row, err := s.queries.GetRecipe(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrRecipeNotFound
	}
	if err != nil {
		return nil, err
	}

	visibility, err := entity.NewVisibility(string(row.Visibility))
	if err != nil {
		return nil, err
	}

	return entity.NewRecipe(
		row.ID,
		row.UserID,
		row.Title,
		row.Description,
		visibility,
	), nil
}

func (s *store) UpdateContent(ctx context.Context, rec *entity.Recipe) error {
	return s.queries.UpdateRecipeContent(ctx, gen.UpdateRecipeContentParams{
		ID:          rec.ID(),
		Title:       rec.Title(),
		Description: rec.Description(),
	})
}

func (s *store) UpdateVisibility(ctx context.Context, rec *entity.Recipe) error {
	return s.queries.UpdateRecipeVisibility(ctx, gen.UpdateRecipeVisibilityParams{
		ID:         rec.ID(),
		Visibility: gen.Visibility(rec.Visibility().String()),
	})
}
