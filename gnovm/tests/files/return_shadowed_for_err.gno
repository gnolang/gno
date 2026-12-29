package main

func f() (r int) {
	for r := 0; r < 1; r++ {
		return
	}
	return
}

func main() {
	println(f())
}

// Error:
// main/return_shadowed_for_err.gno:5:3-9: result parameter r not in scope at return

// TypeCheckError:
// main/return_shadowed_for_err.gno:5:3: result parameter r not in scope at return; main/return_shadowed_for_err.gno:4:6: 	inner declaration of var r int
