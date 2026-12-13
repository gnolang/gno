package main

// A and V share the getter d, which reads V: V's initializer reaches V
// through d, an initialization cycle that gc rejects. The walk reaches V
// from inside d (A -> d -> V -> d), with d already on its path; no function
// recurses.

var A = d()

var V = d()

func d() int { return V + 1 }

func main() { println(A, V) }

// Error:
// main/var_initorder_sharedfn_cycle.gno:10:5: circular dependency: V -> d -> V

// TypeCheckError:
// main/var_initorder_sharedfn_cycle.gno:10:5: initialization cycle for V; main/var_initorder_sharedfn_cycle.gno:10:5: 	V refers to d; main/var_initorder_sharedfn_cycle.gno:12:6: 	d refers to V
