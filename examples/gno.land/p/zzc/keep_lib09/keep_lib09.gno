package keep_lib09

type Box struct {
	V int
}

func (b *Box) Set(v int) { b.V = v }

type Setter interface {
	Set(int)
}
