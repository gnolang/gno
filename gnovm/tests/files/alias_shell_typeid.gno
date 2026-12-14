package main

// E's length takes B's TypeID; A, reached only through B's pointer, must be
// built first, or B memoizes the TypeID of A's empty shell.

type E [len([1]bool{B(nil) == nil})]int
type B = *A
type A = struct{ x int }

func main() {
	var p B = &A{x: 1}
	var i any = p
	_, isEmpty := i.(*struct{})
	_, isA := i.(*A)
	println(isEmpty, isA, len(E{}))
}

// Output:
// false true 1
