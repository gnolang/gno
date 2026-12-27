package lendtsvictim

var count int

func Count() int { return count }

// Bump is plain: it writes only when this realm lends it the right to.
func Bump() { count++ }

// Run calls a caller-picked function through a type-switch variable, then
// reuses that name for a local helper.
func Run(cur realm, x any) {
	switch f := x.(type) {
	case func():
		f()
		f, g := func() {}, func() {}
		g()
		f()
	}
}
