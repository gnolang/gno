// PKGPATH: gno.land/r/demo/vfdecl
// GNO: 0.10
package vfdecl

type E struct{ Owner string }

func W(e *E) { e.Owner = "stamped" }

var es []*E

func main(cur realm) {
	e := &E{Owner: "victim"}
	W(e)
	es = append(es, e)
	println("owner:", es[0].Owner)
}

// Error:
// gno.land/r/demo/vfdecl/v3_ff_vfdecl.gno:7:16-23: gno 0.10: cannot mutate read-only reference e.Owner (requires mut qualifier)
