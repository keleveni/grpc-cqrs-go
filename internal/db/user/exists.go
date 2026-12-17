package user

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
	recipecmd "github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/command"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/db/gen"
)

// existence は recipe の command.Users 実装。共有・移譲の相手が存在するかを調べる。
type existence struct {
	queries *gen.Queries
}

func NewExistence(pool *pgxpool.Pool) recipecmd.Users {
	return &existence{queries: gen.New(pool)}
}

func (e *existence) Exists(ctx context.Context, id string) (bool, error) {
	return e.queries.ExistsUser(ctx, id)
}
