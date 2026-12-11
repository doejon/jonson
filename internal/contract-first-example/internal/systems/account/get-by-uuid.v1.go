package account

import (
	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/models/common"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// JonsonValidate applies the rules of the contract to the params of GetByUuidV1; add the rules of this
// endpoint below.
func (p *GetByUuidV1Params) JonsonValidate(v *jonson.Validator) {
	p.jonsonOpenapiValidate(v)
}

// GetByUuidV1 implements [AccountContract.GetByUuidV1].
func (a *Account) GetByUuidV1(ctx *jonson.Context, _ *jonson.Private, _ jonson.HttpPost, p *GetByUuidV1Params) (*GetByUuidV1Result, error) {
	found := store.RequireStore(ctx).Account(p.Uuid)
	if found == nil {
		return nil, common.ErrAccountNotFound
	}
	return &GetByUuidV1Result{Account: toInfo(found)}, nil
}
