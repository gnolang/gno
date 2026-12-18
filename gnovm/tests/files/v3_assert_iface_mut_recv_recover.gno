// PKGPATH: gno.land/r/demo/v3assertifacemutrecvrecover
// GNO: 0.10
package v3assertifacemutrecvrecover

type Box struct{ V int }

func (b mut *Box) add(d int) { b.V += d }

type adder interface{ add(int) }

var saved = &Box{V: 1}

func try(x any) {
	defer func() { println("recovered:", recover() != nil) }()
	ai := x.(adder)
	ai.add(5)
}

func main(cur realm) {
	try(saved)
	println("box:", saved.V)
}

// Output:
// recovered: true
// box: 1
