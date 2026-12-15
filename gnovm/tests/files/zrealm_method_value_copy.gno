// PKGPATH: gno.land/r/test/methodcopy
package methodcopy

type Counter struct{ N [1]int }

func (c Counter) Show() {
	c.N[0]++
	println(c.N[0])
}

// The filetest reloads the package after initialization.
var show = Counter{N: [1]int{10}}.Show

func main() {
	defer show()
	defer show()
	show()
	show()
}

// Output:
// 11
// 11
// 11
// 11
