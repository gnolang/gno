// PKGPATH: gno.land/r/demo/v3sortroslice
// GNO: 0.10
package v3sortroslice

import "sort"

var ro = []int{3, 1, 2}

func get() []int { return ro }

// A read-only slice converted to sort.IntSlice cannot be sort.Sort's mut
// sort.Interface: IntSlice.Swap needs a mut receiver.
func main(cur realm) {
	sort.Sort(sort.IntSlice(get()))
}

// Error:
// gno.land/r/demo/v3sortroslice/v3_sort_ro_slice_to_mut.gno:14:2-33: interrealm v3: cannot use read-only sort.IntSlice as mut sort.Interface: method Swap needs a mut receiver (pass a mut value)
