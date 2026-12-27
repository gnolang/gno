package mvvictim

import "gno.land/p/demo/tests/mvhold"

var Secret = 1

func Do(cur realm, k int) {
	switch k {
	case 0:
		mvhold.NilRecv(&Secret)
	case 1:
		mvhold.ValueRecv(&Secret)
	case 2:
		mvhold.ObjRecv(&Secret)
	case 3:
		mvhold.Lit(&Secret)
	}
}

func Get() int { return Secret }
