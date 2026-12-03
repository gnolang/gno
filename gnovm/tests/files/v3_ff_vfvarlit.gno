// PKGPATH: gno.land/r/demo/vfvarlit
// GNO: 0.10
package vfvarlit

type E struct{ Owner string }

var W = func(e *E) { e.Owner = "stamped" }

var es []*E

func main(cur realm) {
	e := &E{Owner: "victim"}
	W(e)
	es = append(es, e)
	println("owner:", es[0].Owner)
}

// Error:
// gno.land/r/demo/vfvarlit/v3_ff_vfvarlit.gno:7:22-29: interrealm v3: cannot mutate read-only reference e<VPBlock(1,0)>.Owner (requires mut qualifier)
