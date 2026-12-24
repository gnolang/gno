package ifaceself2

import "gno.land/p/demo/tests/ifaceself"

func Run(p *int) { ifaceself.Do(ifaceself.New(), p) }
