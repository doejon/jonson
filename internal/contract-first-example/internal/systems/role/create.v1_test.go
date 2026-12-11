package role_test

import (
	"testing"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/models/common"
	"github.com/doejon/jonson/internal/contract-first-example/internal/systems/role"
)

func TestCreateV1(t *testing.T) {
	var res *role.CreateV1Result
	st, err := run(t, func(ctx *jonson.Context) (err error) {
		res, err = role.CreateV1(ctx, &role.CreateV1Params{Name: "auditor", Permissions: []common.Permission{common.PermissionRead}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if r := st.Role(res.Role.Uuid); r == nil || r.Name != "auditor" || len(r.Permissions) != 1 || r.NeedsApproval {
		t.Fatalf("unexpected role: %+v", r)
	}

	_, err = run(t, func(ctx *jonson.Context) error {
		_, err := role.CreateV1(ctx, &role.CreateV1Params{Name: "auditor", Permissions: []common.Permission{"delete"}})
		return err
	})
	if c := code(t, err); c != jonson.ErrInvalidParams.Code {
		t.Fatalf("unknown permission: got code %d", c)
	}

	// the handwritten JonsonValidate in create.v1.go
	_, err = run(t, func(ctx *jonson.Context) error {
		_, err := role.CreateV1(ctx, &role.CreateV1Params{Name: "auditor", Permissions: []common.Permission{common.PermissionRead, common.PermissionRead}})
		return err
	})
	if c := code(t, err); c != jonson.ErrInvalidParams.Code {
		t.Fatalf("duplicate permission: got code %d", c)
	}
}
