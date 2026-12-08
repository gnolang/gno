package discovery

import (
	"github.com/gnolang/gno/tm2/pkg/amino"
)

var Package = amino.RegisterPackage(amino.NewPackage(
	"github.com/gnolang/gno/tm2/pkg/p2p/discovery",
	"p2p",
	amino.GetCallersDirname(),
).
	WithTypes(
		&Request{},
		&Response{},
	),
)

// The type URLs decodeMsg accepts, read once Package has registered them
var (
	requestTypeURL  = amino.GetTypeURL(&Request{})
	responseTypeURL = amino.GetTypeURL(&Response{})
)
