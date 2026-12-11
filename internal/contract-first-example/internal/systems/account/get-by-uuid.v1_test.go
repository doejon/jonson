package account_test

import (
	"testing"
	"uuid"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/models/common"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
	"github.com/doejon/jonson/internal/contract-first-example/internal/systems/account"
)

func TestGetByUuidV1(t *testing.T) {
	var res *account.GetByUuidV1Result
	_, err := run(t, func(ctx *jonson.Context) (err error) {
		res, err = account.GetByUuidV1(ctx, &account.GetByUuidV1Params{Uuid: store.AdminUuid})
		return err
	})
	if err != nil || res.Account.Uuid != store.AdminUuid {
		t.Fatalf("admin: %v %+v", err, res)
	}

	_, err = run(t, func(ctx *jonson.Context) error {
		_, err := account.GetByUuidV1(ctx, &account.GetByUuidV1Params{Uuid: uuid.MustParse("00000000-0000-4000-8000-0000000000ff")})
		return err
	})
	if c := code(t, err); c != common.ErrAccountNotFound.Code {
		t.Fatalf("unknown account: got code %d", c)
	}
}
