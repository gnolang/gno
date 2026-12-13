package main

// As var_initorder_recfn3, with the variable reached through mutual
// recursion: a -> F -> G -> v -> G.

func F() int { return G() }

func G() int {
	if v == 0 {
		return 1
	}
	return F()
}

var a = F()

var v = G()

func main() { println(a, v) }

// Error:
// main/var_initorder_recfn4.gno:17:5: circular dependency: v -> G -> v

// TypeCheckError:
// main/var_initorder_recfn4.gno:17:5: initialization cycle for v; main/var_initorder_recfn4.gno:17:5: 	v refers to G; main/var_initorder_recfn4.gno:8:6: 	G refers to v
