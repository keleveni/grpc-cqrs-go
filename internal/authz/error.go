package authz

import "errors"

var (
	ErrUnknownObjectType = errors.New("unknown object type")
	ErrUnknownRelation   = errors.New("unknown relation")
	ErrPermissionDenied  = errors.New("permission denied")
	ErrAlreadyExists     = errors.New("relation already exists")
	// ErrNotShared は共有の解除で、相手が解除できる relation（editor）を持たないとき。
	ErrNotShared = errors.New("not shared with this user")
	// ErrSameOwner は owner の移譲先が、いまの owner 自身のとき。
	ErrSameOwner = errors.New("new owner is the current owner")
)
