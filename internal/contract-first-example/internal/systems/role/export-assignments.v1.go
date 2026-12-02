package role

import (
	"encoding/csv"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/models/common"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// JonsonValidate applies the rules of the contract to the params of ExportAssignmentsV1; add the rules of this
// endpoint below.
func (p *ExportAssignmentsV1HttpParams) JonsonValidate(v *jonson.Validator) {
	p.jonsonOpenapiValidate(v)
}

// ExportAssignmentsV1 implements [RoleHttpContract.ExportAssignmentsV1].
func (r *RoleHttp) ExportAssignmentsV1(ctx *jonson.Context, _ *jonson.Private, w *jonson.HttpResponseWriter, p *ExportAssignmentsV1HttpParams) error {
	st := store.RequireStore(ctx)
	if st.Role(p.RoleUuid) == nil {
		return common.ErrRoleNotFound // nothing written yet: served as JSON error
	}
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="assignments.csv"`)
	out := csv.NewWriter(w)
	if p.Separator != nil && *p.Separator == "semicolon" {
		out.Comma = ';'
	}
	out.Write([]string{"roleUuid", "accountUuid", "validFromDatetime", "validUntilDatetime"})
	for _, a := range st.Assignments(p.RoleUuid) {
		out.Write([]string{a.RoleUuid.String(), a.AccountUuid.String(), a.ValidFromDatetime, a.ValidUntilDatetime})
	}
	out.Flush()
	return out.Error()
}
