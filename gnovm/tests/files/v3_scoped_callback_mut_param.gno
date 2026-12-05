// PKGPATH: gno.land/r/demo/v3scopedcbmut
// GNO: 0.10
package v3scopedcbmut

// The regexp replaceAll shape: a literal passed straight to a `scoped func`
// parameter is scoped, so it may take a mut parameter and capture locals.

type Regexp struct{ sep byte }

func (re *Regexp) replaceAll(src []byte, repl scoped func(dst mut []byte, m []int) mut []byte) []byte {
	var dst mut []byte
	last := 0
	for i := 0; i < len(src); i++ {
		if src[i] == re.sep {
			dst = append(dst, src[last:i]...)
			dst = repl(dst, []int{i, i + 1})
			last = i + 1
		}
	}
	return append(dst, src[last:]...)
}

func (re *Regexp) ReplaceAllLiteral(src, repl []byte) []byte {
	return re.replaceAll(src, func(dst mut []byte, match []int) mut []byte {
		return append(dst, repl...)
	})
}

func (re *Regexp) ReplaceAllStringFunc(src string, repl func(string) string) string {
	b := re.replaceAll([]byte(src), func(dst mut []byte, match []int) mut []byte {
		return append(dst, repl(src[match[0]:match[1]])...)
	})
	return string(b)
}

func main(cur realm) {
	re := &Regexp{sep: ','}
	println(string(re.ReplaceAllLiteral([]byte("a,b,c"), []byte("--"))))
	println(re.ReplaceAllStringFunc("a,b", func(s string) string { return "<" + s + ">" }))
}

// Output:
// a--b--c
// a<,>b
