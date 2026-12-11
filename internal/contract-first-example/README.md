# contract-first example

A small access-management service that is built **contract first**. The OpenAPI files under
`api/` are the source of truth. `go tool openapi` checks them against the conventions in
[`cmd/openapi/REQUIREMENTS.md`](../../cmd/openapi/REQUIREMENTS.md) and generates the Go code the
service has to implement.

```
api/services/
  common.yaml                     # global models (PageInfo)  -> internal/models/globals
  access/systems/                 # the one service this server implements
    errors.yaml                   # jonson's predefined errors + service errors -> internal/models/common
    access-commons.yaml           # service-wide models       -> internal/models/common
    account/account.yaml          # system "account"          -> internal/systems/account
    role/role.yaml                # system "role"             -> internal/systems/role
    role/role.http.yaml           # raw HTTP exception (CSV export)
internal/
  generate.go                     # //go:generate go tool openapi generate ...
  systems/<system>/<system>.go    # handwritten system type
  systems/<system>/<fn>.v<N>.go   # one handwritten file per endpoint: params JonsonValidate + method
  systems/<system>/<fn>.v<N>_test.go # and its test
  models/<pkg>/validate.models.go # handwritten model rules, e.g. models/common
  store, auth, app                # in-memory store, X-Account auth, server wiring
cmd/server                        # runs the server
```

## Workflow

1. Scaffold a service or a system. Existing files are never overwritten:
   ```sh
   go tool openapi scaffold -systems api/services/access/systems -system invoice [-http] [-openapi 3.0.3]
   ```
2. Edit the contract.
3. Generate. A violated convention is reported as file + JSON pointer, and nothing gets written:
   ```sh
   go generate ./...
   ```
   On a fresh checkout, run it twice. The first run creates new packages that the second run's
   `cmd/generate` pass still has to process.
4. Implement the stubs. Each endpoint has its own file, `internal/systems/<system>/<fn>.v<N>.go`, which starts
   out as `panic("not implemented")`, and a test `<fn>.v<N>_test.go`, which starts out skipped. An endpoint added
   to the contract later gets its stub on the next `go generate`. Validation rules the contract can't express go into
   `JonsonValidate`, which always calls the generated `jonsonOpenapiValidate(v)` first:
   - rules of one endpoint into the params' `JonsonValidate` that the stub puts above the method
     (`role/create.v1.go`: every permission is listed once),
   - rules of a model into `validate.models.go` of the model's package, followed by `go generate`
     (`models/common/validate.models.go`: a validity starts before it ends). If an implementation drifts from the contract, the build fails
   with `does not implement <System>Contract`.

## Run

```sh
go run ./cmd/server -addr :8080
```

Every call is authenticated with the `X-Account` header. The store seeds an admin account
`00000000-0000-4000-8000-000000000001`.

```sh
A='X-Account: 00000000-0000-4000-8000-000000000001'; J='Content-Type: application/json'
curl -s -H "$A" -H "$J" localhost:8080/account/create.v1 -d '{"email":"alice@example.com","displayName":"Alice"}'
curl -s -H "$A" -H "$J" localhost:8080/role/create.v1 -d '{"name":"auditor","permissions":["read"]}'
curl -s -H "$A" -H "$J" localhost:8080/role/assign.v1 -d '{"roleUuid":"<role>","accountUuid":"<account>","validity":{"validUntilDatetime":"2030-01-01T00:00:00Z"}}'
curl -s -H "$A" -H "$J" localhost:8080/role/list-assignments.v1 -d '{"roleUuid":"<role>"}'
curl -s -H "$A" 'localhost:8080/role/assignments/<role>/export?separator=semicolon'
```

`internal/app/app_test.go` runs the same flow end to end, plus the error cases.
