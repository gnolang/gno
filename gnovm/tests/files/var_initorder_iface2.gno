package main

// Issue gnolang/gno#6625, pointer case. As in var_initorder_iface1, a is
// initialized before s, so M sees a nil s. Default gc prints "7 7" because
// it inlines mk and emits s = &S{n: 7} as static data; gc -N -l and go/types
// order agree with Gno.

type I interface{ M() int }

type T struct{}

type S struct{ n int }

func (T) M() int {
	if s == nil {
		return -1
	}
	return s.n
}

func mk() *S { return &S{n: 7} }

var a = I(T{}).M()

var s = mk()

func main() { println(a, s.n) }

// Output:
// -1 7
