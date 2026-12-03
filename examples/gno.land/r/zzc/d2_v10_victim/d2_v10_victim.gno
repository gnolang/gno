package d2_v10_victim

import "gno.land/p/zzc/legacylib09"

var box = &legacylib09.Box{V: 1}

func WriteOwn(cur realm, v int) int {
	legacylib09.Set(box, v)
	return box.V
}

func Touch() { legacylib09.Set(box, 99) }
func Each(cur realm, f func()) { f() }
func V() int { return box.V }
