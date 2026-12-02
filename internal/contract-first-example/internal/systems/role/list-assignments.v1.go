package role

import (
	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/models/common"
	"github.com/doejon/jonson/internal/contract-first-example/internal/models/globals"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// JonsonValidate applies the rules of the contract to the params of ListAssignmentsV1; add the rules of this
// endpoint below.
func (p *ListAssignmentsV1Params) JonsonValidate(v *jonson.Validator) {
	p.jonsonOpenapiValidate(v)
}

// ListAssignmentsV1 implements [RoleContract.ListAssignmentsV1].
func (r *Role) ListAssignmentsV1(ctx *jonson.Context, _ *jonson.Private, _ jonson.HttpPost, p *ListAssignmentsV1Params) (*ListAssignmentsV1Result, error) {
	st := store.RequireStore(ctx)
	if st.Role(p.RoleUuid) == nil {
		return nil, common.ErrRoleNotFound
	}
	all := st.Assignments(p.RoleUuid)
	limit := 100
	if p.Limit != nil {
		limit = int(*p.Limit)
	}
	out := &ListAssignmentsV1Result{Assignments: []*Assignment{}, Page: &globals.PageInfo{Total: int64(len(all))}}
	for _, a := range all[:min(limit, len(all))] {
		out.Assignments = append(out.Assignments, toAssignment(a))
	}
	return out, nil
}
