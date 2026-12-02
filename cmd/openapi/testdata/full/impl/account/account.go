package account

import (
	"uuid"

	"github.com/doejon/jonson"

	"example.com/x/internal/models/common"
)

type Account struct{}

func NewAccount() *Account { return &Account{} }

func (a *Account) GetByEmailV1(ctx *jonson.Context, _ *jonson.Private, _ jonson.HttpPost, p *GetByEmailV1Params) (*GetByEmailV1Result, error) {
	if p.Email != "alice@example.com" {
		return nil, common.ErrAccountNotFound
	}
	return &GetByEmailV1Result{Uuid: uuid.MustParse("0f8fad5b-d9cb-469f-a165-70867728950e"), Email: p.Email, Permissions: []common.Permission{common.PermissionRead}}, nil
}

func (a *Account) UploadAvatarV1(ctx *jonson.Context, _ *jonson.Private, _ jonson.HttpPost) error {
	return nil
}
