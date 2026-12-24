// PKGPATH: gno.land/r/demo/v3qualname
// GNO: 0.10
package v3qualname

// In a gno 0.10 package `scoped` is a keyword, so not even a field may take
// it as a name. The rule is the deploy gate's; preprocess runs the file.

type S struct {
	scoped int
}

func main() {
	println(S{scoped: 1}.scoped)
}

// Output:
// 1

// TypeCheckError:
// gno.land/r/demo/v3qualname/v3_qualifier_name_refused.gno:9:2: `scoped` is a gno 0.10 type qualifier: it cannot be used as a name
