package main

func main() {
	_ = [...]int{2: 2, 1: 1, 2: 2}
}

// Error:
// duplicate index 2 in array or slice literal

// TypeCheckError:
// main/array9.gno:4:27: duplicate index 2 in array or slice literal
