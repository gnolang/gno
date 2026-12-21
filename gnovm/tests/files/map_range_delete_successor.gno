package main

func main() {
	m := map[int]int{1: 10, 2: 20, 3: 30}
	count := 0
	for k := range m {
		count++
		delete(m, k)
	}
	println("current only", count, len(m))

	m = map[int]int{1: 10, 2: 20, 3: 30}
	count = 0
	for k := range m {
		count++
		if count == 1 {
			delete(m, k%3+1)
		}
	}
	println("successor only", count, len(m))

	deleteBoth(false)
	deleteBoth(true)
}

func deleteBoth(insert bool) {
	m := map[int]int{1: 10, 2: 20, 3: 30}
	count := 0
	for k, v := range m {
		if current, ok := m[k]; !ok || current != v {
			println("stale entry", k, v)
		}
		if k == 4 {
			continue // Go may or may not visit the new entry.
		}
		count++
		if count == 1 {
			delete(m, k)
			if insert {
				m[4] = 40
			}
			// Gno's successor is 2. For any first key in Go,
			// choose a different original key, still unvisited.
			delete(m, k%3+1)
		}
	}
	println("both, insert", insert, "original visits", count, "remaining", len(m))
}

// Output:
// current only 3 0
// successor only 2 2
// both, insert false original visits 2 remaining 1
// both, insert true original visits 2 remaining 2
