package keep_victim

type Secret struct {
	V int
}

var sec = &Secret{V: 7}

func GetSecret() *Secret { return sec }
