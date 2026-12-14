// PKGPATH: gno.land/p/demo/v3ta3
// GNO: 0.10
package v3ta3

type T struct{ F int }

func g(a, b mut *T) (mut *T, mut *T) { return a, b }

func f(a *T, b mut *T) { b.F = 9 }

func main() {
	t := &T{F: 1}
	f(g(t, t))
	println(t.F)
}

// Output:
// 9
