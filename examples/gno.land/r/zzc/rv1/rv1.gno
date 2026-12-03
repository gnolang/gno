package rv1

type Box struct{ V int }

func (b *Box) Set(v int) { b.V = v }

var box = &Box{V: 1}

func Peek() *Box                   { return box }
func Reset()                       { box.V = 42 }
func Apply(cur realm, f func(int)) { f(5) }
func Each(cur realm, f func())     { f() }
func V() int                       { return box.V }
