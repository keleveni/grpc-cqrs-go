package user

import (
	"github.com/google/wire"
)

var Set = wire.NewSet(
	NewStore,
	NewExistence,
)
