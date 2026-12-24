// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type T struct{ next mut func() int }

var saved = &T{}

func Get() *T { return saved }

func main(cur realm) { println(Get().next == nil) }

// Output:
// true
