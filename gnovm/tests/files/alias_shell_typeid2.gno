package main

// As alias_shell_typeid, through a chain of aliases and a constant.

const N = len([2]bool{C(nil) == nil, D{} == D{}})

type E [N]int
type C = *B
type D = [1]C
type B = []A
type A = struct{ x int }

func main() {
	var c C = &B{{1}}
	var i any = c
	_, ok := i.(*[]A)
	var j any = D{}
	_, ok2 := j.([1]*[]A)
	println(ok, ok2, len(E{}))
}

// Output:
// true true 2
