// PKGPATH: gno.land/r/lendlintfactory
package lendlintfactory

var (
	count   int
	factory func() func(realm)
)

// A crossing literal a stored factory returns writes when called with cross.
func main(cur realm) {
	factory = func() func(realm) { return func(cur realm) { count++ } }
	factory()(cross(cur))
	println(count)
}

// Output:
// 1
