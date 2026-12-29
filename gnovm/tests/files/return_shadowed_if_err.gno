package main

func f() (r int) {
	if r := 2; r > 1 {
		return
	}
	return
}

func main() {
	println(f())
}

// Error:
// main/return_shadowed_if_err.gno:5:3-9: result parameter r not in scope at return

// TypeCheckError:
// main/return_shadowed_if_err.gno:5:3: result parameter r not in scope at return; main/return_shadowed_if_err.gno:4:5: 	inner declaration of var r int
