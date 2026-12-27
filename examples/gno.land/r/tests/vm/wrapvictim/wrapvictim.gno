// Package wrapvictim imports wraplib, not farlib, and calls caller-supplied
// library closures however they are wrapped, on a fresh slice or its own data.
package wrapvictim

import "gno.land/p/demo/tests/wraplib"

var data = []int{0}

// Give and GiveFar return closures made while this realm runs.
func Give(cur realm) func([]int)    { return wraplib.Maker() }
func GiveFar(cur realm) func([]int) { return wraplib.Far() }

// GiveAll returns a closure in containers this realm builds; far picks wraplib.Far.
func GiveAll(cur realm, far bool) ([]func([]int), map[int]func([]int), *func([]int)) {
	f := wraplib.Maker()
	if far {
		f = wraplib.Far()
	}
	return []func([]int){f}, map[int]func([]int){0: f}, &f
}

// Each function below calls the closure on a fresh slice and returns d[0].
func Direct(cur realm, f func([]int)) int            { return run(f) }
func Slice(cur realm, fs []func([]int)) int          { return run(fs[0]) }
func Map(cur realm, fs map[int]func([]int)) int      { return run(fs[0]) }
func Ptr(cur realm, p *func([]int)) int              { return run(*p) }
func Captured(cur realm, get func() func([]int)) int { return run(get()) }
func Local(cur realm) int                            { return run(wraplib.Maker()) }
func LocalFar(cur realm) int                         { return run(wraplib.Far()) }

func run(f func([]int)) int {
	d := []int{0}
	f(d)
	return d[0]
}

// Store calls the closure on this realm's saved data.
func Store(cur realm, f func([]int))                  { f(data) }
func StoreSlice(cur realm, fs []func([]int))          { fs[0](data) }
func StoreMap(cur realm, fs map[int]func([]int))      { fs[0](data) }
func StorePtr(cur realm, p *func([]int))              { (*p)(data) }
func StoreCaptured(cur realm, get func() func([]int)) { get()(data) }
func StoreLocal(cur realm)                            { wraplib.Maker()(data) }

func Get() int { return data[0] }
