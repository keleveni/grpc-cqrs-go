package command

import (
	"context"
	"uuid"

	"github.com/kodaikumatani/grpc-cqrs-go/internal/app/recipe/entity"
	"github.com/kodaikumatani/grpc-cqrs-go/internal/authz"
)

type Storage interface {
	// CreateWithOwner はレシピと、その owner の tuple を 1 つのトランザクションで書く。
	// 片方だけが残ることはない（owner のいないレシピを作らない）。
	CreateWithOwner(ctx context.Context, recipe *entity.Recipe, owner *authz.Tuple) error
	Get(ctx context.Context, id uuid.UUID) (*entity.Recipe, error)
	// UpdateContent は title と description だけを書く。ほかの列は触らない。
	UpdateContent(ctx context.Context, rec *entity.Recipe) error
	// UpdateVisibility は visibility だけを書く。ほかの列は触らない。
	UpdateVisibility(ctx context.Context, rec *entity.Recipe) error
}

// Users は共有・移譲の相手が存在するユーザーかを調べる。
type Users interface {
	Exists(ctx context.Context, id string) (bool, error)
}
