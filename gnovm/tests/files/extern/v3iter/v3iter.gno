package v3iter

func Run(cb scoped func())  { cb() }
func Run2(cb scoped func()) { cb(); cb() }
