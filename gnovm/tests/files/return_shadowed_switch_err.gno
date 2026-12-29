package main

func f() (r int) {
	switch r := 2; {
	case r > 1:
		return
	}
	return
}

func main() {
	println(f())
}

// Error:
// main/return_shadowed_switch_err.gno:6:3-9: result parameter r not in scope at return

// TypeCheckError:
// main/return_shadowed_switch_err.gno:6:3: result parameter r not in scope at return; main/return_shadowed_switch_err.gno:4:9: 	inner declaration of var r int
