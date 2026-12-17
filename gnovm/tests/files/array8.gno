package main

func main() {
	a := [...]int{5: 1, 2, 1: 7}
	println(len(a), a[6], a[1], a[5])

	const k = 1
	b := [...]int{4: 14, 25, k: 33, 34}
	println(len(b), b[1], b[2], b[5])
}

// Output:
// 7 2 7 1
// 6 33 34 25
