package common

import (
	"time"

	"github.com/doejon/jonson"
)

// JonsonValidate adds a rule the contract cannot express to the rules of Validity. It applies wherever Validity
// is used, e.g. in role/assign.v1.
func (p *Validity) JonsonValidate(v *jonson.Validator) {
	p.jonsonOpenapiValidate(v)
	if p.ValidFromDatetime == nil {
		return
	}
	from, errFrom := time.Parse(time.RFC3339, *p.ValidFromDatetime)
	until, errUntil := time.Parse(time.RFC3339, p.ValidUntilDatetime)
	// malformed values are reported by the contract's rules already
	v.Path("validFromDatetime").Check(errFrom != nil || errUntil != nil || from.Before(until), "must be before validUntilDatetime")
}
