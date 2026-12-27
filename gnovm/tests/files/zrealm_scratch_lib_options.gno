// PKGPATH: gno.land/r/tests/vm/scratchliboptions
package scratchliboptions

import "gno.land/r/tests/vm/optrender"

// A realm's non-crossing Render runs read-only; library code it calls by name
// writes the objects made during that read-only stretch through option
// closures, a local helper and a lent literal.
func main() {
	println(optrender.Render(""))
}

// Output:
// pager 4 10 3
