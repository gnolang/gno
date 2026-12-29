package main

func f() (r int) {
	for _, r := range []int{3} {
		_ = r
		return
	}
	return
}

func main() {
	println(f())
}

// Error:
// main/return_shadowed_range_err.gno:6:3-9: result parameter r not in scope at return

// TypeCheckError:
// main/return_shadowed_range_err.gno:6:3: result parameter r not in scope at return; main/return_shadowed_range_err.gno:4:9: 	inner declaration of var r int
