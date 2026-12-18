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
// gno.land/r/demo/vfdecl/v3_ff_vfdecl.gno:7:16-23: interrealm v3: cannot mutate read-only reference e<VPBlock(1,0)>.Owner (requires mut qualifier)
