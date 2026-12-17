package authz

import (
	"uuid"
)

type Tuple struct {
	id         uuid.UUID
	objectType ObjectType
	objectID   string
	relation   Relation
	userID     string
}

func (t *Tuple) ID() uuid.UUID          { return t.id }
func (t *Tuple) ObjectType() ObjectType { return t.objectType }
func (t *Tuple) ObjectID() string       { return t.objectID }
func (t *Tuple) Relation() Relation     { return t.relation }
func (t *Tuple) UserID() string         { return t.userID }

func NewTuple(
	id uuid.UUID,
	objectType ObjectType,
	objectID string,
	relation Relation,
	userID string,
) *Tuple {
	return &Tuple{
		id:         id,
		objectType: objectType,
		objectID:   objectID,
		relation:   relation,
		userID:     userID,
	}
}

type ObjectType string

const (
	ObjectRecipe ObjectType = "recipe"
)

func (t ObjectType) String() string {
	return string(t)
}

func NewObjectType(object string) (ObjectType, error) {
	switch object {
	case ObjectRecipe.String():
		return ObjectRecipe, nil
	default:
		return "", ErrUnknownObjectType
	}
}

type Relation string

const (
	RelOwner  Relation = "owner"
	RelEditor Relation = "editor"
)

func (r Relation) String() string {
	return string(r)
}

func NewRelation(relation string) (Relation, error) {
	switch relation {
	case RelOwner.String():
		return RelOwner, nil
	case RelEditor.String():
		return RelEditor, nil
	default:
		return "", ErrUnknownRelation
	}
}

// NewShareableRelation は共有で相手に渡せる relation を返す。
// owner は共有では渡せない（owner はちょうど 1 人で、変えるのは移譲だけ）ので、owner は ErrUnknownRelation になる。
func NewShareableRelation(relation string) (Relation, error) {
	if relation == RelOwner.String() {
		return "", ErrUnknownRelation
	}

	return NewRelation(relation)
}

type Permission int

const (
	PermEdit Permission = iota
	PermDelete
	PermShare
	PermManage
)

var permissionRelations = map[ObjectType]map[Permission][]Relation{
	ObjectRecipe: {
		PermEdit:   {RelEditor, RelOwner},
		PermDelete: {RelOwner},
		PermShare:  {RelOwner},
		// manage はレシピの管理（公開範囲の変更）
		PermManage: {RelOwner},
	},
}
