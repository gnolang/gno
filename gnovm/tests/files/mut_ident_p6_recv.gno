package main

type T struct{ v int }

func (mut T) Get() int { return mut.v }
func main()            { println(T{3}.Get()) }

// Output:
// 3
