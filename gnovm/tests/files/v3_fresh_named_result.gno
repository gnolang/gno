// PKGPATH: gno.land/r/demo/v3freshnamed
// GNO: 0.10
package v3freshnamed

type Bytes []byte

const greet = "hey"

// Globals made by a string-to-slice conversion are fresh, like []byte{...}.
var (
	gA = Bytes("hello")
	gB = []rune(greet)
)

// Named slice results set only to fresh slices are fresh locals.
func build() (out []string) {
	out = append(out, "hi")
	out[0] = "ok"
	return
}

func reslice() (out []byte, n int) {
	out = make([]byte, 4)
	out = out[:2]
	out[0] = 'A'
	if true {
		out := 123 // a new variable
		n = out
	}
	return
}

func conv(s string) (out []byte) {
	out = []byte(nil)
	out = []byte(s)
	out[0] = 'X'
	return
}

func main(cur realm) {
	gA[0] = 'H'
	gB[0] = 'H'
	f := func() (out []int) {
		out = append(out, 1)
		out[0] = 2
		return
	}
	r, n := reslice()
	println(string(gA), string(gB), build(), string(r[:1]), n, string(conv("yz")), f())
}

// Output:
// Hello Hey slice[("ok" string)] A 123 Xz slice[(2 int)]
