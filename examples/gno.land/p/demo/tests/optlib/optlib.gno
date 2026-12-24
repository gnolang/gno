// Package optlib builds values through option closures and local helpers,
// writing only the objects it just made.
package optlib

type Box struct {
	size int
	name string
}

type Option func(*Box)

func WithSize(n int) Option { return func(b *Box) { b.size = n } }

func WithName(s string) Option { return func(b *Box) { b.name = s } }

// New applies each option to a fresh Box.
func New(opts ...Option) Box {
	b := Box{size: 1, name: "box"}
	for _, apply := range opts {
		apply(&b)
	}
	return b
}

func (b Box) Size() int      { return b.size }
func (b Box) Name() string   { return b.name }
func (b *Box) Grow(n int)    { b.size += n }
func (b *Box) Each(f func()) { f() }

// Twice grows a fresh Box through a local helper.
func Twice(n int) int {
	b := &Box{}
	grow := func() { b.size += n }
	grow()
	grow()
	return b.size
}

// Build hands a fresh Box to f.
func Build(f func(b *Box)) int {
	b := &Box{}
	f(b)
	return b.size
}

// SetTo returns a closure writing n through its argument.
func SetTo(n int) func(p *int) { return func(p *int) { *p = n } }
