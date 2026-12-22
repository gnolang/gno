package main

func main() {
	var a, b uint256 = 1<<200 + 12345, 1<<100 + 7
	var x, y, z uint256 = 1<<120 + 12345, 1<<110 + 7, 1<<64 + 3
	var c uint256
	var t bool
	for i := 0; i < 200; i++ {
		c = x * y / z
	}
	_, _, _, _, _, _, _ = a, b, x, y, z, c, t
}

// Gas:
// 0
