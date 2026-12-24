// PKGPATH: gno.land/r/demo/v3curlocal
// GNO: 0.10
package v3curlocal

// Only the cur parameter is fixed; a local holding a realm may change.
func main(cur realm) {
	steps := 0
	for r := cur; r.IsCode(); r = r.Previous() {
		steps++
		if steps > 10 {
			break
		}
	}
	println(steps)
}

// Output:
// 1
