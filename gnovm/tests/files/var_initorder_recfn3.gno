package main

// v = F() reaches v through G. No function recurses, but F is shared: the
// walk meets v from inside F (a -> F -> G -> v -> F), with F already on its
// path. gc rejects it as an initialization cycle.

var a = F()

func F() int { return G() }

func G() int { return v }

var v = F()

func main() { println(a, v) }

// Error:
// main/var_initorder_recfn3.gno:13:5: circular dependency: v -> F -> G -> v

// TypeCheckError:
// main/var_initorder_recfn3.gno:13:5: initialization cycle for v; main/var_initorder_recfn3.gno:13:5: 	v refers to F; main/var_initorder_recfn3.gno:9:6: 	F refers to G; main/var_initorder_recfn3.gno:11:6: 	G refers to v
