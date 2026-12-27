// PKGPATH: gno.land/r/demo/v3sortro
// GNO: 0.10
package v3sortro

import "sort"

type byN []int

func (s byN) Len() int           { return len(s) }
func (s byN) Less(i, j int) bool { return s[i] < s[j] }
func (s mut byN) Swap(i, j int)  { s[i], s[j] = s[j], s[i] }

// sort.Sort takes the narrowed plain sort.Interface; it is gno 0.9 code, so
// the realm's Swap reached from it runs read-only and cannot write s.
func main(cur realm) {
	s := []int{9, 7, 8}
	var x mut sort.Interface = byN(s)
	x.Swap(0, 1)
	println(s)
	sort.Sort(x)
}

// Output:
// slice[(7 int),(9 int),(8 int)]

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): s[i]
