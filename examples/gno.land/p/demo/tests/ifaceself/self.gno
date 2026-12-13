package ifaceself

type Bumper interface{ Bump(p *int) }

type T struct{}

func (T) Bump(p *int) { *p += 1 }

// Do calls its own package's method through an interface.
func Do(b Bumper, p *int) { b.Bump(p) }

func New() Bumper { return T{} }
