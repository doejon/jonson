package accessControl

import "github.com/doejon/jonson"

// JonsonValidate adds a rule the contract cannot express to the contract's rules
func (p *GrantAccessV1Params) JonsonValidate(v *jonson.Validator) {
	p.jonsonOpenapiValidate(v)
	v.Path("reason").Check(p.Reason != "none", "must explain the grant")
}
