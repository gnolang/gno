package legacylib09

type Box struct {
	V int
}

func Set(b *Box, v int) {
	b.V = v
}
