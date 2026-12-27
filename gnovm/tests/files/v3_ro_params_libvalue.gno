// PKGPATH: gno.land/r/demo/v3roprml
// GNO: 0.10
package v3roprml

import (
	"chain/params"

	"filetests/extern/v3prml"
)

func call(fn func(string, string)) {
	defer func() { println("by value:", recover()) }()
	fn("k", "value")
}

func get() string { s, _ := params.GetString("k"); return s }

// A library function entered through a value runs read-only (R2c): it sets
// no param. Called by name, or lending a callback, it keeps the caller's mode.
func main(cur realm) {
	v3prml.SetParam("k", "named")
	println("named:", get())
	call(v3prml.SetParam)
	println("after:", get())
	each := v3prml.Each
	each(func() { params.SetString("k", "lent") })
	println("lent:", get())
}

// Output:
// named: named
// by value: read-only code cannot set a realm param
// after: named
// lent: lent
