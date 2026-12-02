package role_test

import (
	"strings"
	"testing"
	"uuid"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/models/common"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
	"github.com/doejon/jonson/internal/contract-first-example/internal/systems/role"
)

var unknownUuid = uuid.MustParse("00000000-0000-4000-8000-0000000000ff")

func TestAssignV1(t *testing.T) {
	assign := func(ctx *jonson.Context, roleUuid, accountUuid uuid.UUID) (*role.AssignV1Result, error) {
		return role.AssignV1(ctx, &role.AssignV1Params{RoleUuid: roleUuid, AccountUuid: accountUuid, Validity: &common.Validity{ValidUntilDatetime: "2030-01-01T00:00:00Z"}})
	}
	newRole := func(st *store.Store, needsApproval bool) uuid.UUID {
		return st.CreateRole("auditor", []string{"read"}, needsApproval, store.AdminUuid, 0).Uuid
	}

	t.Run("assigns once", func(t *testing.T) {
		_, err := run(t, func(ctx *jonson.Context) error {
			id := newRole(store.RequireStore(ctx), false)
			res, err := assign(ctx, id, store.AdminUuid)
			if err != nil || res.Assigned == nil || res.Assigned.AccountUuid != store.AdminUuid {
				t.Fatalf("assign: %v %+v", err, res)
			}
			_, err = assign(ctx, id, store.AdminUuid)
			return err
		})
		if c := code(t, err); c != role.ErrAlreadyAssigned.Code {
			t.Fatalf("second assign: got code %d", c)
		}
	})

	// the model rule of Validity (models/common/validate.models.go) applies to the params of assign.v1
	t.Run("validity starts after it ends", func(t *testing.T) {
		from := "2031-01-01T00:00:00Z"
		_, err := run(t, func(ctx *jonson.Context) error {
			_, err := role.AssignV1(ctx, &role.AssignV1Params{RoleUuid: newRole(store.RequireStore(ctx), false), AccountUuid: store.AdminUuid,
				Validity: &common.Validity{ValidFromDatetime: &from, ValidUntilDatetime: "2030-01-01T00:00:00Z"}})
			return err
		})
		e, ok := err.(*jonson.Error)
		if !ok || e.Code != jonson.ErrInvalidParams.Code || len(e.Data.Details) != 1 ||
			strings.Join(e.Data.Details[0].Data.Path, ".") != "validity.validFromDatetime" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("needs approval", func(t *testing.T) {
		_, err := run(t, func(ctx *jonson.Context) error {
			res, err := assign(ctx, newRole(store.RequireStore(ctx), true), store.AdminUuid)
			if err == nil && (res.ApprovalRequired == nil || res.Assigned != nil) {
				t.Fatalf("expected approvalRequired: %+v", res)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	for name, tc := range map[string]struct {
		account uuid.UUID
		known   bool
		want    int
	}{
		"unknown role":    {store.AdminUuid, false, common.ErrRoleNotFound.Code},
		"unknown account": {unknownUuid, true, common.ErrAccountNotFound.Code},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := run(t, func(ctx *jonson.Context) error {
				id := unknownUuid
				if tc.known {
					id = newRole(store.RequireStore(ctx), false)
				}
				_, err := assign(ctx, id, tc.account)
				return err
			})
			if c := code(t, err); c != tc.want {
				t.Fatalf("got code %d, want %d", c, tc.want)
			}
		})
	}
}
