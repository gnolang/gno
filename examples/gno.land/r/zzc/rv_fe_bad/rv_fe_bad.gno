package rv_fe_bad

type Box struct{ V int }

func (b *Box) Set(v int) { b.V = v }
