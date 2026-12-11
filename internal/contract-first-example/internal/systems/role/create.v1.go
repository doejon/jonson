package role

import (
	"uuid"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/models/common"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// JonsonValidate applies the rules of the contract to the params of CreateV1, plus the rule of this endpoint:
// every permission is listed once.
func (p *CreateV1Params) JonsonValidate(v *jonson.Validator) {
	p.jonsonOpenapiValidate(v)
	seen := map[common.Permission]bool{}
	for i, perm := range p.Permissions {
		v.Path("permissions", v.Index(i)).Check(!seen[perm], "is listed twice")
		seen[perm] = true
	}
}

// CreateV1 implements [RoleContract.CreateV1].
func (r *Role) CreateV1(ctx *jonson.Context, caller *jonson.Private, _ jonson.HttpPost, p *CreateV1Params) (*CreateV1Result, error) {
	var permissions []string
	for _, perm := range p.Permissions {
		permissions = append(permissions, string(perm))
	}
	needsApproval := p.NeedsApproval != nil && *p.NeedsApproval
	created := store.RequireStore(ctx).CreateRole(p.Name, permissions, needsApproval, uuid.MustParse(caller.AccountUuid()), jonson.RequireTime(ctx).Now().Unix())
	return &CreateV1Result{Role: toInfo(created)}, nil
}
