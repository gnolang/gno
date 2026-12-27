// PKGPATH: gno.land/r/demo/v3muxstored
// GNO: 0.10
package v3muxstored

import "gno.land/p/nt/mux/v0"

var gLog = &mux.ResponseWriter{}

func handle(res *mux.ResponseWriter, req *mux.Request) {
	gLog.Write("seen")
	res.Write("item:" + req.GetVar("id"))
}

var gRouter = mux.NewRouter()

func init() {
	gLog.Write("init")
	gRouter.HandleFunc("item/{id}", handle)
}

// A handler called by value still cannot write the realm's stored objects.
func main(cur realm) {
	println(gRouter.Render("item/42"))
}

// Error:
// gno.land/r/demo/v3muxstored's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): b.buf
