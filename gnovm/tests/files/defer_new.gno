package main

func main() {
	defer new(int)
}

// Error:
// main/defer_new.gno:4:8-16: defer discards result of new

// TypeCheckError:
// main/defer_new.gno:4:8: defer discards result of new(int) (value of type *int)
