// PKGPATH: gno.land/p/demo/v3bma6
// GNO: 0.10
package v3bma6

// Forwarded multi-result arguments with a mut map or destination are accepted.
func pair(d mut []int, s []int) (mut []int, []int) { return d, s }

func pm(m mut map[int]int, k int) (mut map[int]int, int) { return m, k }

func main() {
	s := []int{1, 2}
	n := copy(pair(s, []int{7, 7}))
	m := map[int]int{1: 1, 2: 2}
	delete(pm(m, 1))
	println(n, s[0], s[1], len(m))
}

// Output:
// 2 7 7 1
