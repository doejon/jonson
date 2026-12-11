package account

import (
	"github.com/doejon/jonson/internal/contract-first-example/internal/models/common"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// Account implements AccountContract
type Account struct{}

func NewAccount() *Account {
	return &Account{}
}

func toInfo(a *store.Account) *AccountInfo {
	return &AccountInfo{
		Uuid:        a.Uuid,
		Email:       a.Email,
		DisplayName: a.DisplayName,
		Audit:       &common.Audit{CreatedTs: a.CreatedTs, CreatedByUuid: a.CreatedByUuid},
	}
}
