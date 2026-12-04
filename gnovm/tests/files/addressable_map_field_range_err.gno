package main

type T struct{ n int }

func check(m map[int]T, s []int) {
	for m[0].n = range s {
	}
}

func main() {}

// Error:
// main/addressable_map_field_range_err.gno:6:2-7:3: cannot assign to m<VPBlock(2,0)>[(const (0 int))].n

// TypeCheckError:
// main/addressable_map_field_range_err.gno:6:6: cannot assign to struct field m[0].n in map
