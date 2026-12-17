package v3prml

import "chain/params"

func SetParam(k, v string) { params.SetString(k, v) }

func Each(cb scoped func()) { cb() }
