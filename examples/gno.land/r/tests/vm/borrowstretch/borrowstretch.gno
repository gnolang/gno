package borrowstretch

import "gno.land/p/demo/tests/setlib"

var SavedIntPtr *int

// F is called by value, so it runs read-only.
var F func(p *int, direct bool) = func(p *int, direct bool) {
	if direct {
		*p = 666
	} else {
		setlib.Shared.SetInt(p, 666) // a method of a library-owned value
	}
}

// RunStretch stores a heap item the read-only stretch wrote but did not make.
func RunStretch(cur realm, direct bool) {
	x := 1
	p := &x
	F(p, direct)
	SavedIntPtr = p
}

func Get() int {
	if SavedIntPtr == nil {
		return -1
	}
	return *SavedIntPtr
}
