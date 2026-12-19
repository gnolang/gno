package main

// This checks explicit traversal semantics, not stack safety.
func main() {
	var head any = 42
	for i := 0; i < 200; i++ {
		v := head
		head = &v
	}
	count := 0
	for {
		p, ok := head.(*any)
		if !ok {
			break
		}
		head = *p
		count++
	}
	println(count, head)
}

// Output:
// 200 42
