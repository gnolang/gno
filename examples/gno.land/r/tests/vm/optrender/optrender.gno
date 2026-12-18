package optrender

import (
	"strconv"

	"gno.land/p/demo/tests/optlib"
)

// Render is not crossing: called from another realm it runs read-only, and
// the library it imports may still write the objects made during the call.
func Render(string) string {
	b := optlib.New(optlib.WithSize(4), optlib.WithName("pager"))
	built := optlib.Build(func(b *optlib.Box) { b.Grow(3) })
	return b.Name() + " " + strconv.Itoa(b.Size()) + " " +
		strconv.Itoa(optlib.Twice(5)) + " " + strconv.Itoa(built)
}
