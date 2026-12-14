package main

// An in-range untyped rune with an untyped integer is still an int (#6339
// is not changed here), and a past-int32 one still converts explicitly.

const C = 'a' << 40

func main() {
	var v interface{} = 'a' + 1
	_, isInt := v.(int)
	x := 'a' + 1
	x *= 100000000
	println(isInt, x, 'a'*100000000)
	println(int64(C+1), float64(C*2), string(C+1) == "�", (C+1)>>40)
}

// Output:
// true 9800000000 9700000000
// 106652627894273 2.13305255788544e+14 true 97

// TypeCheckError:
// main/rune_const_default3.gno:13:20: cannot use 'a' * 100000000 (untyped rune constant 9700000000) as rune value in argument to built-in println (overflows)
