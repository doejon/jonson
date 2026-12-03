package role

import (
	"github.com/doejon/jonson/internal/contract-first-example/internal/models/common"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// Role implements RoleContract
type Role struct{}

func NewRole() *Role {
	return &Role{}
}

func toAssignment(a *store.Assignment) *Assignment {
	v := &common.Validity{ValidUntilDatetime: a.ValidUntilDatetime}
	if a.ValidFromDatetime != "" {
		v.ValidFromDatetime = &a.ValidFromDatetime
	}
	return &Assignment{RoleUuid: a.RoleUuid, AccountUuid: a.AccountUuid, Validity: v}
}

func toInfo(r *store.Role) *RoleInfo {
	info := &RoleInfo{Uuid: r.Uuid, Name: r.Name, NeedsApproval: r.NeedsApproval, Permissions: []common.Permission{}}
	for _, p := range r.Permissions {
		info.Permissions = append(info.Permissions, common.Permission(p))
	}
	return info
}
