package main

func f() (r int) {
	{
		const r = 2
		return
	}
	return
}

func main() {
	println(f())
}

// Error:
// main/return_shadowed_const_err.gno:6:3-9: result parameter r not in scope at return

// TypeCheckError:
// main/return_shadowed_const_err.gno:6:3: result parameter r not in scope at return; main/return_shadowed_const_err.gno:5:9: 	inner declaration of var r int
