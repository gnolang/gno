package main

type T struct{ n int }

var g T

func (t *T) Inc() { t.n++ }
func mkp() *T     { return &g }

func main() {
	p := &(g)
	(*T)(p).Inc()
	(g).Inc()
	(*T).Inc(&g)
	interface{}(&g).(*T).Inc()
	println(g.n)
	mkp().n = 5
	var y interface{} = p
	y.(*T).n = 4
	s := []int{0}
	[]int(s)[0] = g.n
	m := map[int]int{}
	var a [1]int
	m[0], a[0] = s[0], 2
	for a[0], p.n = range s {
		func() { a[0] += p.n }()
	}
	_, s[0] = a, a[0]
	println(m[0], s[0], g.n)
}

// Output:
// 4
// 4 4 4
