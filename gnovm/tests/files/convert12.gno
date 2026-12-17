package main

// Converting a string to a slice whose element type is a declared type over
// rune gives elements of that declared type, as in Go.

type Mode rune

type Modes []Mode

const AdminMode Mode = 'a'

func main() {
	probe := []Mode("a")[0]
	println(probe == AdminMode)

	seen := map[Mode]bool{AdminMode: true}
	seen[probe] = true
	println(len(seen))

	_, isMode := any(probe).(Mode)
	println(isMode)

	// A declared slice type and a multibyte rune take the same path.
	named := Modes("é")
	println(named[0] == Mode('é'))

	// A plain rune slice keeps the int32 element type.
	_, isRune := any([]rune("a")[0]).(int32)
	println(isRune)
}

// Output:
// true
// 1
// true
// true
// true
