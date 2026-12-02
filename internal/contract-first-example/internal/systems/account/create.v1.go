package account

import (
	"uuid"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// JonsonValidate applies the rules of the contract to the params of CreateV1; add the rules of this
// endpoint below.
func (p *CreateV1Params) JonsonValidate(v *jonson.Validator) {
	p.jonsonOpenapiValidate(v)
}

// CreateV1 implements [AccountContract.CreateV1].
func (a *Account) CreateV1(ctx *jonson.Context, caller *jonson.Private, _ jonson.HttpPost, p *CreateV1Params) (*CreateV1Result, error) {
	created := store.RequireStore(ctx).CreateAccount(p.Email, p.DisplayName, uuid.MustParse(caller.AccountUuid()), jonson.RequireTime(ctx).Now().Unix())
	return &CreateV1Result{Account: toInfo(created)}, nil
}
