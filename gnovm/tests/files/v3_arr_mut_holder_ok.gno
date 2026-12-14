// PKGPATH: gno.land/p/demo/arrj
// GNO: 0.10
package arrj

type T struct{ F int }

type S struct{ a [1]mut *T }

func ok(s mut *S) { s.a[0].F = 9 }
func main()       { t := &T{}; ok(&S{a: [1]mut *T{t}}); println(t.F) }

// Output:
// 9
