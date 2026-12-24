// PKGPATH: gno.land/p/demo/v3dr3
// GNO: 0.10
package v3dr3

type T struct{ F int }

func main() {
	p := &T{F: 1}
	p, j := &T{F: 2}, 1
	p.F += j
	if true {
		p := 7
		_ = p
	}
	println(p.F)
}

// Output:
// 3
