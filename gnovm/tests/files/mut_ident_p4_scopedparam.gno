package main

func apply(scoped func() int) int { return scoped() }
func main()                       { println(apply(func() int { return 5 })) }

// Output:
// 5
