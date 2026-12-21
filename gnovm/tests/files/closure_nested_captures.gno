package main

type inner struct {
	items []int
	key   int
}

type outer struct{ inner }
type myArr [1]int

// Package-level init-order dependencies referenced from closures in range,
// switch, or shift expressions must remain visible to codaInitOrderDeps, and
// deferred shift rewriting must keep ATTR_PREPROCESS_INCOMPLETE intact.
var initOrderRange = func() int {
	r := 0
	for range func() []int { r = initOrderTarget; return nil }() {
	}
	return r
}()

var initOrderSwitch = func() int {
	r := 0
	switch func() int { r = initOrderTarget; return 0 }() {
	}
	return r
}()

var initOrderShift = 1 << func() int { return initOrderShiftCount }()

var initOrderTarget = 42
var initOrderShiftCount = 3

func main() {
	// Collect closures capturing loop var i across all fixed paths (#6464).
	var fs []func()
	for i := 0; i < 3; i++ {
		fs = append(fs, func() {
			// 1. for-range expression and promoted embedded-field range operand.
			for _, v := range func() []int { println("range", i); return []int{i * 10} }() {
				println("range-val", v)
			}
			for _, v := range func() outer { return outer{inner{items: []int{i + 100}}} }().items {
				println("embed-range", v)
			}
			// 2. value switch tag (plain, with init, promoted field, shift RHS).
			switch func() int { println("switch-tag", i); return i }() {
			case 1:
				println("switch-hit", i)
			}
			switch x := 10; func() int { return i + x }() {
			case 12:
				println("switch-init-hit", i)
			}
			switch func() outer { return outer{inner{key: i}} }().key {
			case 2:
				println("embed-switch-hit", i)
			}
			switch 1 << func() int { return i }() {
			case 4:
				println("shift-switch-hit", i)
			}
			// 3. value switch case (single, multi-expr, implicit named-type conversion).
			switch 1 {
			case func() int { println("switch-case", i); return i }():
				println("switch-case-hit", i)
			}
			switch 2 {
			case func() int { return i + 10 }(), func() int { return i }():
				println("multi-case-hit", i)
			}
			switch (myArr{1}) {
			case func() [1]int { println("switch-conv", i); return [1]int{i} }():
				println("switch-conv-hit", i)
			}
			// 4. type switch tag.
			switch v := func() any { println("typeswitch", i); return i }().(type) {
			case int:
				println("typeswitch-val", v)
			}
			// 5. shift LHS in nested block and &i RefExpr inside range closure.
			if true {
				s := 1
				println("shift-lhs", func() int { return i + 1 }()<<s)
			}
			for range func() []int { p := &i; *p += 10; return nil }() {
			}
			println("ref-range", i)
		})
	}
	for _, f := range fs {
		f()
	}

	// 6. Multi-level mutation across range, switch tag, and switch case.
	count := 0
	func() {
		for range func() []int { count += 1; return []int{0} }() {
			switch func() int { count += 2; return 1 }() {
			case func() int { count += 4; return 1 }():
				count += 8
			}
		}
	}()
	println("count", count)

	// 7. Package-level init order dependencies and deferred shift preprocessing.
	println("init", initOrderRange, initOrderSwitch, initOrderShift)
}

// Output:
// range 0
// range-val 0
// embed-range 100
// switch-tag 0
// switch-case 0
// switch-conv 0
// typeswitch 0
// typeswitch-val 0
// shift-lhs 2
// ref-range 10
// range 1
// range-val 10
// embed-range 101
// switch-tag 1
// switch-hit 1
// switch-case 1
// switch-case-hit 1
// switch-conv 1
// switch-conv-hit 1
// typeswitch 1
// typeswitch-val 1
// shift-lhs 4
// ref-range 11
// range 2
// range-val 20
// embed-range 102
// switch-tag 2
// switch-init-hit 2
// embed-switch-hit 2
// shift-switch-hit 2
// switch-case 2
// multi-case-hit 2
// switch-conv 2
// typeswitch 2
// typeswitch-val 2
// shift-lhs 6
// ref-range 12
// count 15
// init 42 42 8
