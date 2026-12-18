package v3prm

import "chain/params"

type Cell struct{ X int }

func SetFlag(c mut *Cell) { params.SetString("flag", "set") }
