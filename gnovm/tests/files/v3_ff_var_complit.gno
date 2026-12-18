// PKGPATH: gno.land/r/demo/vfcomplit
// GNO: 0.10
package vfcomplit

type E struct{ Owner string }

type Holder struct {
	W func(*E)
}

var H = &Holder{
	W: func(e *E) { e.Owner = "stamped" },
}

var es []*E

func main(cur realm) {
	e := &E{Owner: "victim"}
	H.W(e)
	es = append(es, e)
	println("owner:", es[0].Owner)
}

// Error:
// gno.land/r/demo/vfcomplit/v3_ff_var_complit.gno:12:18-25: interrealm v3: cannot mutate read-only reference e<VPBlock(1,0)>.Owner (requires mut qualifier)
