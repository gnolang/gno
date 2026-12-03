// PKGPATH: gno.land/r/demo/vfmap
// GNO: 0.10
package vfmap

type E struct{ Owner string }

var M = map[string]func(*E){
	"w": func(e *E) { e.Owner = "stamped" },
}

var es []*E

func main(cur realm) {
	e := &E{Owner: "victim"}
	M["w"](e)
	es = append(es, e)
	println("owner:", es[0].Owner)
}

// Error:
// interrealm v3: cannot mutate read-only reference e<VPBlock(1,0)>.Owner (requires mut qualifier)
