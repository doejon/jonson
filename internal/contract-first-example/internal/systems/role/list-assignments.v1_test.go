package role_test

import (
	"testing"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/models/common"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
	"github.com/doejon/jonson/internal/contract-first-example/internal/systems/role"
)

func TestListAssignmentsV1(t *testing.T) {
	_, err := run(t, func(ctx *jonson.Context) error {
		st := store.RequireStore(ctx)
		id := st.CreateRole("auditor", []string{"read"}, false, store.AdminUuid, 0).Uuid
		for _, email := range []string{"a@example.com", "b@example.com"} {
			acc := st.CreateAccount(email, email, store.AdminUuid, 0)
			st.Assign(&store.Assignment{RoleUuid: id, AccountUuid: acc.Uuid, ValidUntilDatetime: "2030-01-01T00:00:00Z"})
		}
		limit := int32(1)
		res, err := role.ListAssignmentsV1(ctx, &role.ListAssignmentsV1Params{RoleUuid: id, Limit: &limit})
		if err != nil {
			return err
		}
		if len(res.Assignments) != 1 || res.Page.Total != 2 {
			t.Fatalf("unexpected page: %+v %+v", res.Assignments, res.Page)
		}
		_, err = role.ListAssignmentsV1(ctx, &role.ListAssignmentsV1Params{RoleUuid: unknownUuid})
		return err
	})
	if c := code(t, err); c != common.ErrRoleNotFound.Code {
		t.Fatalf("unknown role: got code %d", c)
	}
}
