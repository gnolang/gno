package main

func check(m map[int]int) {
	int(m[0]) = 1
}

func main() {}

// Error:
// main/addressable_conversion_map_err.gno:4:2-15: cannot assign to m<VPBlock(1,0)>[(const (0 int))]

// TypeCheckError:
// main/addressable_conversion_map_err.gno:4:2: cannot assign to int(m[0]) (neither addressable nor a map index expression)
