// PKGPATH: gno.land/p/demo/v3nic4
// GNO: 0.10
package v3nic4

type T struct{ F int }

func isNil(x mut any) bool { return x == nil }

// A variable declared by x := any(nil) holds any value a plain any holds,
// and any(nil) itself fits a mut any.
func show(ro *T) any {
	x := any(nil)
	println(x == nil, isNil(any(nil)))
	x = 5
	println(x)
	x = ro
	return x
}

func main() {
	t := &T{F: 1}
	println(show(t).(*T).F)
}

// Output:
// true true
// 5
// 1
