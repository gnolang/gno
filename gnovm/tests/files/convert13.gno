package main

// A string converted to a declared rune slice round-trips through string(),
// append and map keys as in Go, at the extremes of the conversion too.

type Mode rune

type Modes []Mode

type S string

func main() {
	e := Modes("")
	println(len(e), string(e) == "")

	m := Modes("\U0010FFFFx")
	println(len(m), m[0] == Mode('\U0010FFFF'), string(m) == "\U0010FFFFx")

	// Invalid UTF-8 decodes to U+FFFD, one rune per bad byte.
	inv := Modes("\xff\xfe")
	println(len(inv), inv[0] == Mode(0xFFFD), string(inv) == "��")

	// A declared string source takes the same path.
	println(string(Modes(S("ab"))) == "ab")

	dst := append(Modes{'x'}, Modes("ab")...)
	println(len(dst), dst[0] == Mode('x'), dst[2] == 'b')

	keys := map[Mode]string{}
	keys[Modes("a")[0]] = "first"
	keys[Mode('a')] = "second"
	println(len(keys), keys[Modes("a")[0]])
}

// Output:
// 0 true
// 2 true true
// 2 true true
// true
// 3 true true
// 1 second
