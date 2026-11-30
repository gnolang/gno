package main

type T struct{}

func (T) Get() {}

func check(x T) {
	x.Get = func() {}
}

func main() {}

// Error:
// main/addressable_method_value_err.gno:8:2-19: cannot assign to x<VPBlock(1,0)>.Get

// TypeCheckError:
// main/addressable_method_value_err.gno:8:2: cannot assign to x.Get (neither addressable nor a map index expression)
