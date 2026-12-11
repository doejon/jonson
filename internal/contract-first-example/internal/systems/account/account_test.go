package account_test

import (
	"testing"

	"github.com/doejon/jonson"
	"github.com/doejon/jonson/jonsontest"

	"github.com/doejon/jonson/internal/contract-first-example/internal/app"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// run calls fn as the admin account against a fresh store
func run(t *testing.T, fn func(ctx *jonson.Context) error) (*store.Store, error) {
	t.Helper()
	st := store.New()
	mock := jonsontest.NewAuthClientMock()
	admin := mock.NewAccount(store.AdminUuid.String()).Authorized()
	factory, methods := app.Methods(st, jonson.NewDebugSecret(), mock)
	return st, jonsontest.NewContextBoundary(t, factory, methods, admin.Provide).Run(fn)
}

// code returns the jonson error code of err, 0 if err is nil
func code(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	e, ok := err.(*jonson.Error)
	if !ok {
		t.Fatalf("not a jonson error: %v", err)
	}
	return e.Code
}
