package main

func main() {
	m := map[int]int{1: 10, 2: 20, 3: 30}
	count, total := 0, 0
	for k, v := range m {
		count++
		total += v
		delete(m, k)
		delete(m, 1)
		delete(m, 2)
		delete(m, 3)
	}
	println("visits", count, "empty", len(m) == 0, "readAll", total == 60)
}

// Output:
// visits 1 empty true readAll false
