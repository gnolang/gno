package main

func f(x any) (r int) {
	switch r := x.(type) {
	case int:
		_ = r
		return
	}
	return
}

func main() {
	println(f(1))
}

// Error:
// main/return_shadowed_typeswitch_err.gno:7:3-9: result parameter r not in scope at return

// TypeCheckError:
// main/return_shadowed_typeswitch_err.gno:7:3: result parameter r not in scope at return; main/return_shadowed_typeswitch_err.gno:4:9: 	inner declaration of var r int
