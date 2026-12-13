package secp256k1mldsa65

import (
	"github.com/gnolang/gno/tm2/pkg/amino"
)

var Package = amino.RegisterPackage(amino.NewPackage(
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1mldsa65",
	"tm",
	amino.GetCallersDirname(),
).WithDependencies().WithTypes(
	PubKeySecp256k1MLDSA65{}, "PubKeySecp256k1MLDSA65",
	PrivKeySecp256k1MLDSA65{}, "PrivKeySecp256k1MLDSA65",
))
