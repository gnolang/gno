package main

// A write through a converted pointer must leave the variable with its own
// declared type, and so with its own methods, however the write is spelled.

type Evil string

func (e Evil) String() string { return "Evil.String" }
func (e Evil) IsValid() bool  { return true }

func (e *Evil) Set(s string) { *e = Evil(s) }

type Num int

func (n Num) Who() string { return "Num" }

type Other int

func (n Other) Who() string { return "Other" }

type Char rune

func (c Char) Who() string { return "Char" }

type Point struct{ X, Y int }

func (p Point) Who() string { return "Point" }

type OtherPoint struct{ X, Y int }

func (p OtherPoint) Who() string { return "OtherPoint" }

type List []int

func (l List) Who() string { return "List" }

type OtherList []int

type Byte byte

func (b Byte) Who() string { return "Byte" }

type OtherByte byte

func (b OtherByte) Who() string { return "OtherByte" }

type Yes bool

type Whoer interface{ Who() string }

type OtherWhoer interface{ Who() string }

type Holder struct{ A address }

func two() (Evil, int) { return "two", 0 }

func result() (a address) {
	p := (*Evil)(&a)
	defer func() { *p = "result" }()
	return "unset"
}

func main() {
	var a address
	p := (*Evil)(&a)

	*p = Evil("assign")
	println(a.String(), a.IsValid())
	(*p) = "paren"
	println(a.String())
	*&*p = "ref"
	println(a.String())
	*p += "+add"
	println(a.String())
	p.Set("method")
	println(a.String())
	func() { *p = "closure" }()
	println(a.String())

	// Several values.
	var n int
	*p, n = "multi", 1
	println(a.String(), n)
	n, *p = 2, "multi-last"
	println(a.String(), n)
	*p, n = two()
	println(a.String(), n)
	var ok bool
	*p, ok = map[int]Evil{1: "comma-ok"}[1]
	println(a.String(), ok)
	counts := map[string]int{}
	counts["k"], *p = 3, "multi-index"
	println(a.String(), counts["k"])

	// Range, as value and as key.
	for _, *p = range []Evil{"range"} {
	}
	println(a.String())
	for _, *p = range map[int]Evil{1: "range-map"} {
	}
	println(a.String())
	for *p = range map[Evil]int{"range-map-key": 1} {
	}
	println(a.String())
	var b address
	q := (*Evil)(&b)
	for *q, *p = range map[Evil]Evil{"key": "value"} {
	}
	println(b.String(), a.String())
	var num Num
	pn := (*int)(&num)
	for *pn, *p = range []Evil{"x", "indexed"} {
	}
	println(num.Who(), num, a.String())
	keys := []int{0}
	for keys[0], *p = range []Evil{"index-key"} {
	}
	println(a.String())
	for counts["k"], *p = range []Evil{"map-key"} {
	}
	println(a.String())
	var c Char
	pc := (*rune)(&c)
	for *pn, *pc = range "abc" {
	}
	println(num.Who(), num, c.Who(), c)

	// Other places a variable can live.
	h := &Holder{}
	*(*Evil)(&h.A) = "field"
	println(h.A.String())
	s := make([]address, 1, 3)
	*(*Evil)(&s[:3][2]) = "element"
	println(s[:3][2].String())
	r := new(address)
	*(*Evil)(r) = "new"
	println((*r).String())
	x := result()
	println(x.String())

	// Other kinds.
	*(*Other)(&num) = 7
	println(num.Who(), num)
	var pt Point
	*(*OtherPoint)(&pt) = OtherPoint{1, 2}
	println(pt.Who(), pt.X, pt.Y)
	// Writing the key changes ps[0], but not the value read from it before.
	ps := []OtherPoint{{8, 9}}
	for ps[0].X, *(*OtherPoint)(&pt) = range ps {
	}
	println(pt.Who(), pt.X, ps[0].X)
	var l List
	*(*[]int)(&l) = []int{1, 2}
	println(l.Who(), len(l))
	*(*[]int)(&l) = nil
	println(l.Who(), l == nil)
	// An unnamed value takes p's element type first, then the variable's own.
	po := (*OtherList)(&l)
	for _, *po = range [][]int{{5}} {
	}
	println(l.Who(), l[0])
	for _, *po = range map[int][]int{1: {6}} {
	}
	println(l.Who(), l[0])
	*po, ok = map[int][]int{1: {7}}[1]
	println(l.Who(), l[0])
	var u []int
	*(*List)(&u) = List{3}
	_, ok = any(u).([]int)
	println(ok)
	bs := []Byte{1, 2}
	*(*OtherByte)(&bs[1]) = 9
	println(bs[1].Who(), bs[1])

	var plain bool
	*(*Yes)(&plain) = Yes(true)
	_, ok = any(plain).(bool)
	println(ok)

	// An interface variable still takes the type of the value.
	var w Whoer = Num(1)
	*(*OtherWhoer)(&w) = Other(2)
	println(w.Who())

	// A nil converted pointer still panics as a nil dereference.
	defer func() { println(recover()) }()
	*(*Evil)((*address)(nil)) = "nil"
}

// Output:
// assign false
// paren
// ref
// ref+add
// method
// closure
// multi 1
// multi-last 2
// two 0
// comma-ok true
// multi-index 3
// range
// range-map
// range-map-key
// key value
// Num (1 main.Num) indexed
// index-key
// map-key
// Num (2 main.Num) Char (99 main.Char)
// field
// element
// new
// result
// Num (7 main.Num)
// Point 1 2
// Point 8 0
// List 2
// List true
// List 5
// List 6
// List 7
// true
// Byte (9 main.Byte)
// true
// Other
// runtime error: nil pointer dereference
