// Package farlib makes a writer closure, for tests of a library the acting
// realm does not import directly.
package farlib

// Maker returns a closure that writes 77 into v[0].
func Maker() func(v []int) { return func(v []int) { v[0] = 77 } }
