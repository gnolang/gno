package main

type T struct{ n int }

func check() {
	_ = &T(T{2})
}

func main() {}

// Error:
// main/addressable_conversion_literal_err.gno:6:6-14: invalid operation: cannot take address of (const-type main.T){(const (2 int))} (value of type main.T)

// TypeCheckError:
// main/addressable_conversion_literal_err.gno:6:7: invalid operation: cannot take address of T(T{…}) (value of struct type T)
