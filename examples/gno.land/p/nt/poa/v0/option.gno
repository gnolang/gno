package poa

import "gno.land/p/sys/validators/v0"

type Option interface {
	apply(*PoA)
}

type initialSetOption struct {
	validators []validators.Validator
}

func (o initialSetOption) apply(p *PoA) {
	for _, validator := range o.validators {
		p.validators.Set(validator.Address.String(), validator)
	}
}

// WithInitialSet sets the initial PoA validator set
func WithInitialSet(validators []validators.Validator) Option {
	return initialSetOption{validators: validators}
}
