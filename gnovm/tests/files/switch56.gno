package main

// Type switch variable with the same name as a type listed in a multi-type case
// (and composite types referencing it) must not shadow the type during case
// expression evaluation.

type T int

type Tag interface {
	Label() string
}

type A struct{}

func (A) Label() string { return "A" }

type B struct{}

func (B) Label() string { return "B" }

func matchMulti(x any) {
	switch T := x.(type) {
	case string, T:
		println("string-or-T", T != nil)
	case []T, *T:
		println("composite-T", T != nil)
	default:
		println("default", T == nil)
	}
}

func matchFirstAndNil(x any) {
	switch T := x.(type) {
	case T, string:
		println("T-or-string", T != nil)
	case nil, *T:
		println("nil-or-ptr", T == nil)
	}
}

func matchSingle(x any) {
	switch T := x.(type) {
	case T:
		println("single-T", int(T))
	case nil:
		println("single-nil", T == nil)
	}
}

func matchShadowTag(x Tag) {
	switch x := x.(type) {
	case A, B:
		println("tag", x.Label())
	default:
		println("tag-nil", x == nil)
	}
}

func main() {
	var v T = 42
	matchMulti(v)
	matchMulti("hi")
	matchMulti(&v)
	matchMulti([]T{v})
	matchMulti(nil)

	matchFirstAndNil(v)
	matchFirstAndNil("yo")
	matchFirstAndNil(nil)
	matchFirstAndNil(&v)

	matchSingle(v)
	matchSingle(nil)

	matchShadowTag(A{})
	matchShadowTag(B{})
	matchShadowTag(nil)
}

// Output:
// string-or-T true
// string-or-T true
// composite-T true
// composite-T true
// default true
// T-or-string true
// T-or-string true
// nil-or-ptr true
// nil-or-ptr false
// single-T 42
// single-nil true
// tag A
// tag B
// tag-nil true
