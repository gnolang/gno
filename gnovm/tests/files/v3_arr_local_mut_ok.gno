// PKGPATH: gno.land/p/demo/h1
// GNO: 0.10
package h1

type T struct{ F int }

func ok(p mut *T) {
	arr := [1]mut *T{p}
	arr[0].F = 9
}
func main() { t := &T{F: 1}; ok(t); println(t.F) }

// Output:
// 9
