package tuple

import (
	"context"
	"errors"
	"uuid"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/authz"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/db/gen"
)

type store struct {
	pool    *pgxpool.Pool
	queries *gen.Queries
}

func NewStore(pool *pgxpool.Pool) authz.Storage {
	return &store{pool: pool, queries: gen.New(pool)}
}

func (s *store) TransferOwner(
	ctx context.Context,
	objectType authz.ObjectType,
	objectID string,
	from, to string,
) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }() // Commit 済みなら何もしない

	q := s.queries.WithTx(tx)

	// owner の tuple を消せなければ、from は owner ではない（同時の別の移譲が先に通った場合も含む）
	n, err := q.DeleteOwnerTuple(ctx, gen.DeleteOwnerTupleParams{
		ObjectType: objectType.String(),
		ObjectID:   objectID,
		UserID:     from,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return authz.ErrPermissionDenied
	}

	// ユーザーごとの relation は高々 1 つ。to がもともと持っていた relation（editor）は置き換える
	if err := q.DeleteUserTuples(ctx, gen.DeleteUserTuplesParams{
		ObjectType: objectType.String(),
		ObjectID:   objectID,
		UserID:     to,
	}); err != nil {
		return err
	}

	for _, t := range []struct {
		relation authz.Relation
		userID   string
	}{
		{authz.RelOwner, to},
		{authz.RelEditor, from},
	} {
		if err := q.CreateTuple(ctx, gen.CreateTupleParams{
			ID:         uuid.New(),
			ObjectType: objectType.String(),
			ObjectID:   objectID,
			Relation:   t.relation.String(),
			UserID:     t.userID,
		}); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

func (s *store) CreateTuple(ctx context.Context, tuple *authz.Tuple) error {
	err := s.queries.CreateTuple(ctx, gen.CreateTupleParams{
		ID:         tuple.ID(),
		ObjectType: tuple.ObjectType().String(),
		ObjectID:   tuple.ObjectID(),
		Relation:   tuple.Relation().String(),
		UserID:     tuple.UserID(),
	})

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return authz.ErrAlreadyExists
	}

	return err
}

func (s *store) DeleteTuple(ctx context.Context, id uuid.UUID) error {
	return s.queries.DeleteTuple(ctx, id)
}

func (s *store) ListRelations(
	ctx context.Context,
	objectType authz.ObjectType,
	objectID string,
	userID string,
) ([]*authz.Tuple, error) {
	rows, err := s.queries.ListRelations(ctx, gen.ListRelationsParams{
		ObjectType: objectType.String(),
		ObjectID:   objectID,
		UserID:     userID,
	})
	if err != nil {
		return nil, err
	}

	tuples := make([]*authz.Tuple, len(rows))
	for i, row := range rows {
		objectType, err := authz.NewObjectType(row.ObjectType)
		if err != nil {
			return nil, err
		}

		relation, err := authz.NewRelation(row.Relation)
		if err != nil {
			return nil, err
		}

		tuples[i] = authz.NewTuple(
			row.ID,
			objectType,
			row.ObjectID,
			relation,
			row.UserID,
		)
	}

	return tuples, nil
}

func (s *store) ListObjectIDs(
	ctx context.Context,
	objectType authz.ObjectType,
	userID string,
	relations []authz.Relation,
) ([]string, error) {
	names := make([]string, 0, len(relations))
	for _, r := range relations {
		names = append(names, r.String())
	}

	return s.queries.ListObjectIDsByRelations(ctx, gen.ListObjectIDsByRelationsParams{
		ObjectType: objectType.String(),
		UserID:     userID,
		Relations:  names,
	})
}
