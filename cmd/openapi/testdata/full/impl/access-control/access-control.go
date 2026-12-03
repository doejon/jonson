package accessControl

import (
	"fmt"

	"github.com/doejon/jonson"
)

type AccessControl struct{}

func NewAccessControl() *AccessControl { return &AccessControl{} }

func (a *AccessControl) GrantAccessV1(ctx *jonson.Context, caller *jonson.Private, _ jonson.HttpPost, p *GrantAccessV1Params) (*GrantAccessV1Result, error) {
	return &GrantAccessV1Result{Granted: &Grant{Uuid: p.RoleUuid, AccountUuid: p.AccountUuid, Status: GrantStatusActive}}, nil
}

func (a *AccessControl) ListGrantsV1(ctx *jonson.Context, _ *jonson.Public, _ jonson.HttpGet) (*ListGrantsV1Result, error) {
	return &ListGrantsV1Result{Grants: []*Grant{}}, nil
}

func (a *AccessControl) RevokeAccessV1(ctx *jonson.Context, _ *jonson.Private, _ jonson.HttpPost, p *RevokeAccessV1Params) error {
	return ErrGrantNotFound
}

func (a *AccessControl) RevokeAccessV2(ctx *jonson.Context, _ *jonson.Private, _ jonson.HttpPost, p *RevokeAccessV2Params) (*RevokeAccessV2Result, error) {
	return nil, ErrGrantNotFound
}

func (a *AccessControl) PingV1(ctx *jonson.Context, _ *jonson.Public, _ jonson.HttpGet) error {
	return nil
}

type AccessControlHttp struct{}

func (a *AccessControlHttp) ExportGrantV1(ctx *jonson.Context, caller *jonson.Private, w *jonson.HttpResponseWriter, p *ExportGrantV1HttpParams) error {
	w.Header().Set("Content-Type", "text/csv")
	limit := int32(0)
	if p.Limit != nil {
		limit = *p.Limit
	}
	fmt.Fprintf(w, "grant,account,format,limit,watchers\n%s,%s,%s,%d,%d\n", p.GrantUuid, caller.AccountUuid(), p.Format, limit, len(p.WatcherUuid))
	return nil
}

func (a *AccessControlHttp) ReceiveWebhookV1(ctx *jonson.Context, _ *jonson.Public, w *jonson.HttpResponseWriter, p *ReceiveWebhookV1HttpParams) error {
	w.WriteHeader(204)
	return nil
}

func (a *AccessControlHttp) StatusV1(ctx *jonson.Context, _ *jonson.Public, w *jonson.HttpResponseWriter) error {
	_, err := w.Write([]byte("UP"))
	return err
}
