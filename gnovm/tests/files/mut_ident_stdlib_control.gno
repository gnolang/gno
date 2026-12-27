package main

import (
	"bytes"
	"strings"
)

func main() {
	var sb strings.Builder
	sb.WriteString("hi")
	var bb bytes.Buffer
	bb.WriteString("yo")
	println(sb.String(), bb.String())
}

// Output:
// hi yo
