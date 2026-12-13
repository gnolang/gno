package ed25519mldsa65

import (
	"github.com/gnolang/gno/tm2/pkg/amino"
)

var Package = amino.RegisterPackage(amino.NewPackage(
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519mldsa65",
	"tm",
	amino.GetCallersDirname(),
).WithDependencies().WithTypes(
	PubKeyEd25519MLDSA65{}, "PubKeyEd25519MLDSA65",
	PrivKeyEd25519MLDSA65{}, "PrivKeyEd25519MLDSA65",
))
