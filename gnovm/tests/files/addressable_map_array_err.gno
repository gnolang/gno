package main

func check(m map[int][3]int) {
	m[0][1] += 2
}

func main() {}

// Error:
// main/addressable_map_array_err.gno:4:2-14: cannot assign to m<VPBlock(1,0)>[(const (0 int))][(const (1 int))]

// TypeCheckError:
// main/addressable_map_array_err.gno:4:2: cannot assign to m[0][1] (neither addressable nor a map index expression)
