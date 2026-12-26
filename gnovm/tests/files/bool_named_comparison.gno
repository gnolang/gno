package main

// A comparison used as a named bool must have that type, not plain bool.

type Flag bool

func (f Flag) Who() string { return "Flag" }

type T struct{ F Flag }

func is(n int) Flag             { return n == 1 }
func named(n int) (f Flag)      { f = n == 1; return }
func multi(n int) (Flag, int)   { return n == 1, 2 }
func arg(f Flag) string         { return typeOf(f) }
func variadic(f ...Flag) string { return typeOf(f[0]) }
func set(p *Flag, v Flag)       { *p = v }

func typeOf(x any) string {
	switch x.(type) {
	case Flag:
		return "Flag"
	case bool:
		return "bool"
	}
	return "?"
}

func main() {
	n := 1
	var d Flag = n == 1
	println("decl", typeOf(d))
	var f Flag
	f = n == 1
	println("assign", typeOf(f), f.Who())
	f, n = n == 1, 1
	println("tuple", typeOf(f))
	println("return", typeOf(is(n)), typeOf(named(n)))
	f, _ = multi(n)
	println("multi", typeOf(f))
	println("arg", arg(n == 1), variadic(n == 1))
	println("literal", typeOf(T{F: n == 1}.F), typeOf([]Flag{n == 1}[0]), typeOf([1]Flag{n == 1}[0]))
	for k, v := range map[Flag]Flag{n == 1: n == 1} {
		println("map literal", typeOf(k), typeOf(v))
	}
	m := map[Flag]Flag{}
	m[n == 1] = n == 1
	for k, v := range m {
		println("map set", typeOf(k), typeOf(v))
	}
	println("append", typeOf(append([]Flag{}, n == 1)[0]))

	// A write through a pointer keeps the type.
	f = is(n)
	set(&f, false)
	println("pointer", typeOf(f), f.Who())

	// No named type to take.
	b := n == 1
	println("define", typeOf(b))
	var i any = d
	i = n == 1
	println("interface", typeOf(i), typeOf(n == 1), typeOf([]any{n == 1}[0]), typeOf(struct{ X any }{n == 1}.X))

	// A comparison is the same map key as the named value.
	byFlag := map[Flag]int{n == 1: 1}
	byFlag[true]++
	println("one key", len(byFlag), byFlag[n == 1], byFlag[true])

	// Comparing the named value with a comparison compares two values of one type.
	f = n == 1
	println("equal", f == (n == 1), (n == 1) == f, f != (n == 1), is(n) == (n == 1), T{F: n == 1}.F == (n == 1), d == (n == 1))
	switch f {
	case n == 1:
		println("switch match")
	default:
		println("switch no match")
	}

	switch v := !(n == 2); v {
	case n == 1:
		println("unnamed switch match")
	default:
		println("unnamed switch no match")
	}

	// The result of && has the type of the operands.
	g := d && n == 1
	println("and", typeOf(g))
}

// Output:
// decl Flag
// assign Flag Flag
// tuple Flag
// return Flag Flag
// multi Flag
// arg Flag Flag
// literal Flag Flag Flag
// map literal Flag Flag
// map set Flag Flag
// append Flag
// pointer Flag Flag
// define bool
// interface bool bool bool bool
// one key 1 2 2
// equal true true false true true true
// switch match
// unnamed switch match
// and Flag
