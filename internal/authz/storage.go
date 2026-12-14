package authz

import (
	"context"
	"uuid"
)

type Storage interface {
	CreateTuple(ctx context.Context, tuple *Tuple) error
	DeleteTuple(ctx context.Context, id uuid.UUID) error
	ListRelations(
		ctx context.Context,
		objectType ObjectType,
		objectID string,
		userID string,
	) ([]*Tuple, error)
	// TransferOwner は objectType / objectID の owner を from から to に 1 つのトランザクションで移す。
	// from の owner の tuple を消し、to が持つ tuple をすべて消して、to を owner、from を editor にする。
	// from が owner でなければ ErrPermissionDenied（同時に別の移譲が先に通った場合も含む）。
	TransferOwner(ctx context.Context, objectType ObjectType, objectID, from, to string) error
	// ListObjectIDs は userID が relations のいずれかを持つ objectType の objectID を返す。
	ListObjectIDs(
		ctx context.Context,
		objectType ObjectType,
		userID string,
		relations []Relation,
	) ([]string, error)
}
