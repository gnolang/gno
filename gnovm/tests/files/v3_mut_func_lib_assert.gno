// PKGPATH: gno.land/p/demo/mutfn
// GNO: 0.10
package mutfn

type box struct{ n int }

func bump(v mut any) mut func() { return func() { v.(mut *box).n++ } }

func main() {
	b := &box{}
	f := bump(b)
	f()
	f()
	println(b.n)
}

// Output:
// 2
