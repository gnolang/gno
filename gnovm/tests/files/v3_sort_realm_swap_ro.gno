// PKGPATH: gno.land/r/demo/v3sortro
// GNO: 0.10
package v3sortro

import "sort"

type byN []int

func (s byN) Len() int           { return len(s) }
func (s byN) Less(i, j int) bool { return s[i] < s[j] }
func (s mut byN) Swap(i, j int)  { s[i], s[j] = s[j], s[i] }

// sort is gno 0.10 and sort.Sort takes mut sort.Interface, so the realm's
// Swap reached from it writes s.
func main(cur realm) {
	s := []int{9, 7, 8}
	var x mut sort.Interface = byN(s)
	x.Swap(0, 1)
	println(s)
	sort.Sort(x)
	println(s)
}

// Output:
// slice[(7 int),(9 int),(8 int)]
// slice[(7 int),(8 int),(9 int)]

