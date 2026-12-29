package main

func f() (r int) {
	r = 1
	{
		r := 2
		_ = r
		return
	}
}

func main() {
	println(f())
}

// Error:
// main/return_shadowed_err.gno:8:3-9: result parameter r not in scope at return

// TypeCheckError:
// main/return_shadowed_err.gno:8:3: result parameter r not in scope at return; main/return_shadowed_err.gno:6:3: 	inner declaration of var r int
