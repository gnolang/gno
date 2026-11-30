package main

type T struct{ n int }

func (*T) Inc() {}

func check(x T) {
	_ = T(x).Inc
}

func main() {}

// Error:
// main/addressable_conversion_method_err.gno:8:6-14: cannot call pointer method Inc on main.T

// TypeCheckError:
// main/addressable_conversion_method_err.gno:8:11: cannot call pointer method Inc on T
