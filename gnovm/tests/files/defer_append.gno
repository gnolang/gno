package main

func main() {
	s := []int{1}
	defer append(s, 2)
}

// Error:
// main/defer_append.gno:5:8-20: defer discards result of append

// TypeCheckError:
// main/defer_append.gno:5:8: defer discards result of append(s, 2) (value of type []int)
