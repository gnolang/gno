package falcon512

import (
	"github.com/gnolang/gno/tm2/pkg/amino"
)

var Package = amino.RegisterPackage(amino.NewPackage(
	"github.com/gnolang/gno/tm2/pkg/crypto/falcon512",
	"tm",
	amino.GetCallersDirname(),
).WithDependencies().WithTypes(
	PubKeyFalcon512{}, "PubKeyFalcon512",
	PrivKeyFalcon512{}, "PrivKeyFalcon512",
))
