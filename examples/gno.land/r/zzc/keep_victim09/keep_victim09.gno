package keep_victim09

import "gno.land/p/zzc/keep_lib09"

var box = &keep_lib09.Box{V: 10}

func AsSetter() keep_lib09.Setter { return box }
func BoundSet() func(int) { return box.Set }
func V() int { return box.V }
