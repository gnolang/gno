// Package wraplib makes writer closures, for tests of how a library function
// value is judged however it is wrapped.
package wraplib

import "gno.land/p/demo/tests/farlib"

// Maker returns a closure that writes 44 into v[0].
func Maker() func(v []int) { return func(v []int) { v[0] = 44 } }

// Far returns farlib's closure: its code is farlib's, not wraplib's.
func Far() func(v []int) { return farlib.Maker() }
