// MAXALLOC: 5000000
package main

// A chain of 2000 live closures holds ~8MB of Captures, over the 5MB limit.
func main() {
	var x0, x1, x2, x3, x4, x5, x6, x7, x8, x9 int
	var x10, x11, x12, x13, x14, x15, x16, x17, x18, x19 int
	var x20, x21, x22, x23, x24, x25, x26, x27, x28, x29 int
	var x30, x31, x32, x33, x34, x35, x36, x37, x38, x39 int
	var x40, x41, x42, x43, x44, x45, x46, x47, x48, x49 int
	var x50, x51, x52, x53, x54, x55, x56, x57, x58, x59 int
	var x60, x61, x62, x63, x64, x65, x66, x67, x68, x69 int
	var x70, x71, x72, x73, x74, x75, x76, x77, x78, x79 int
	var x80, x81, x82, x83, x84, x85, x86, x87, x88, x89 int
	var x90, x91, x92, x93, x94, x95, x96, x97, x98, x99 int
	var f func()
	for i := 0; i < 2000; i++ {
		old := f
		f = func() {
			_, _, _, _, _, _, _, _, _, _ = x0, x1, x2, x3, x4, x5, x6, x7, x8, x9
			_, _, _, _, _, _, _, _, _, _ = x10, x11, x12, x13, x14, x15, x16, x17, x18, x19
			_, _, _, _, _, _, _, _, _, _ = x20, x21, x22, x23, x24, x25, x26, x27, x28, x29
			_, _, _, _, _, _, _, _, _, _ = x30, x31, x32, x33, x34, x35, x36, x37, x38, x39
			_, _, _, _, _, _, _, _, _, _ = x40, x41, x42, x43, x44, x45, x46, x47, x48, x49
			_, _, _, _, _, _, _, _, _, _ = x50, x51, x52, x53, x54, x55, x56, x57, x58, x59
			_, _, _, _, _, _, _, _, _, _ = x60, x61, x62, x63, x64, x65, x66, x67, x68, x69
			_, _, _, _, _, _, _, _, _, _ = x70, x71, x72, x73, x74, x75, x76, x77, x78, x79
			_, _, _, _, _, _, _, _, _, _ = x80, x81, x82, x83, x84, x85, x86, x87, x88, x89
			_, _, _, _, _, _, _, _, _, _ = x90, x91, x92, x93, x94, x95, x96, x97, x98, x99
			_ = old
		}
	}
	_ = f
	println("done")
}

// Error:
// allocation limit exceeded
