// Package v3pkg9 is gno 0.9 code handing out its own stored global.
package v3pkg9

type T struct{ N int }

var G = &T{N: 1}

func Get() *T { return G }
