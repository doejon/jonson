// Package app wires the generated contract, its implementation and jonson together.
package app

import (
	"net/http"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/auth"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
	"github.com/doejon/jonson/internal/contract-first-example/internal/systems/account"
	"github.com/doejon/jonson/internal/contract-first-example/internal/systems/role"
)

// Methods returns the factory and the method handler of the access service. Tests pass a mock auth client.
func Methods(st *store.Store, secret jonson.Secret, authClient jonson.AuthClient) (*jonson.Factory, *jonson.MethodHandler) {
	factory := jonson.NewFactory()
	factory.RegisterProvider(store.NewProvider(st))
	factory.RegisterProvider(jonson.NewTimeProvider())
	factory.RegisterProvider(jonson.NewAuthProvider(authClient))

	methods := jonson.NewMethodHandler(factory, secret, &jonson.MethodHandlerOptions{
		// the generated JonsonValidate covers every field; fail at startup if not
		MissingValidationLevel:      jonson.MissingValidationLevelFatal,
		MissingFieldValidationLevel: jonson.MissingValidationLevelFatal,
	})
	// remote procedure calls: /account/create.v1, /role/assign.v1, ...
	methods.RegisterSystem(account.NewAccount())
	methods.RegisterSystem(role.NewRole())
	return factory, methods
}

// New returns the http handler of the access service
func New(st *store.Store, secret jonson.Secret) http.Handler {
	factory, methods := Methods(st, secret, auth.New(st))

	// raw HTTP handlers of the exception file role.http.yaml
	regexps := jonson.NewHttpRegexpHandler(factory, methods)
	role.RegisterRoleHttp(regexps, &role.RoleHttp{})

	return jonson.NewServer(
		jonson.NewHttpRpcHandler(methods, "/rpc"),
		// MCP tools for every RPC method; their descriptions come from the contract
		jonson.NewMcpHandler(methods, "/mcp").ExposeAll(),
		jonson.NewHttpMethodHandler(methods),
		regexps,
	)
}
