// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type config struct{ name string }

type option mut func(c mut *config)

func withName(s string) option { return func(c mut *config) { c.name = s } }

func build(opts mut ...option) mut *config {
	c := &config{}
	for _, o := range opts {
		o(c)
	}
	return c
}

func main(cur realm) { println(build(withName("a"), withName("b")).name) }

// Output:
// b
