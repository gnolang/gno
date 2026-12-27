package v3pibox

type Box struct{ V int }

func (b mut *Box) Bump() { b.V += 100 }

type Bumper interface{ Bump() }
