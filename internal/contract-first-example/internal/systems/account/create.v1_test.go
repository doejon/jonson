package account_test

import (
	"testing"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
	"github.com/doejon/jonson/internal/contract-first-example/internal/systems/account"
)

func TestCreateV1(t *testing.T) {
	var res *account.CreateV1Result
	_, err := run(t, func(ctx *jonson.Context) (err error) {
		res, err = account.CreateV1(ctx, &account.CreateV1Params{Email: "alice@example.com", DisplayName: "Alice"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Account.Email != "alice@example.com" || res.Account.Audit.CreatedByUuid != store.AdminUuid {
		t.Fatalf("unexpected account: %+v", res.Account)
	}

	_, err = run(t, func(ctx *jonson.Context) error {
		_, err := account.CreateV1(ctx, &account.CreateV1Params{Email: "alice", DisplayName: "Alice"})
		return err
	})
	if c := code(t, err); c != jonson.ErrInvalidParams.Code {
		t.Fatalf("invalid email: got code %d", c)
	}
}
