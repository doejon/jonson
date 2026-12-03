# cmd/openapi: requirements

Contract-first code generation for jonson. The generator reads OpenAPI contracts that follow the conventions of
§3 and generates Go code that a jonson system must implement. If the contract and the implementation drift apart,
the code must **fail to compile**.

The contracts use a deliberately small subset of OpenAPI 3.0, 3.1 and 3.2, so they generate clean clients and map onto
non-HTTP transports (websockets, MCP). An endpoint is a **remote procedure call**: you call a function with JSON
params and get back a JSON result (inspired by JSON-RPC 2.0). Endpoints that cannot be modeled like that, such as
file downloads, go into a separate exception file (§3.8).

## 1. Invocation

There are two subcommands:

```txt
go run github.com/doejon/jonson/cmd/openapi generate -systems <dir> -out <dir> [-jonson <import path>] [-stubs]
go run github.com/doejon/jonson/cmd/openapi scaffold -systems <dir> [-system <system>] [-http] [-openapi <version>]
```

`generate` turns contracts into Go code (§4–§8):

| Flag | Meaning |
|---|---|
| `-systems` | The `systems` folder of **one** service, `services/<service>/systems` (the layout of §3.1). A jonson server implements exactly one service. |
| `-out` | The Go `internal` folder of the jonson server, e.g. `./internal`. The layout below it is fixed (§4). |
| `-jonson` | Import path of jonson, for forks. Defaults to `github.com/doejon/jonson` (same as `cmd/generate`). |
| `-stubs` | Also write implementation stubs (§8). |

`scaffold` creates new contract files (§9):

| Flag | Meaning |
|---|---|
| `-systems` | Same folder as for `generate`. It is created if it does not exist. |
| `-system` | Optional. System to scaffold inside the service, `[a-z0-9-]+`. |
| `-http` | Optional, requires `-system`. Also scaffold the system's exception file (§3.8). |
| `-openapi` | Optional. OpenAPI version of the new files, `3.0.x`, `3.1.x` or `3.2.x`. Defaults to the version of an existing `errors.yaml`, so all files of a service share one version, else `3.1.1`. Use `3.0.3` if the consumers' client generators do not support 3.1 yet. |

- `generate` must be usable from `//go:generate`.
- The run is deterministic: the same input gives byte-identical output (sorted keys, `gofmt`ed).
- There is no separate checking tool. `generate` enforces every rule of §3 while it parses. Any violation, and
  anything it cannot map, fails the run with the file, the JSON pointer and the reason. It never skips silently.
- It reports **all** violations of a run at once, not only the first, and writes nothing if there is any.

## 2. Module and dependencies

- `cmd/openapi` is a package of the jonson module, like `cmd/generate`, so it always builds against the jonson
  of the same checkout. A service adds it with `tool github.com/doejon/jonson/cmd/openapi`. The YAML library
  is in jonson's `go.mod`, but module graph pruning keeps it out of the build of a service that only imports
  `github.com/doejon/jonson`.
- The generated code needs Go 1.27 or later: it uses the standard library package `uuid`.
- The only new dependency is `go.yaml.in/yaml/v4` (the maintained successor of `gopkg.in/yaml.v3`). No OpenAPI library: the convention subset is small enough to
  model directly.

## 3. Contract conventions

Every rule in this section is checked by `generate` (§1).

**OpenAPI versions.** `openapi` must be `3.0.x`, `3.1.x` or `3.2.x`. Later versions fail until they have been
reviewed. All files of a service, including the shared and global files, must use the same minor version, so a
`$ref` never crosses rule sets. The conventions are the same for every version, and so is the generated code. Only
three keywords differ, and each version accepts only its own form:

| | 3.0.x | 3.1.x / 3.2.x |
|---|---|---|
| exclusive bounds | `minimum: 0` + `exclusiveMinimum: true` | `exclusiveMinimum: 0`, without `minimum` |
| schema examples | `example: <value>` | `examples: [<value>, ...]` (`example` is deprecated and fails) |
| base64 strings (`[]byte`) | `format: byte` | `contentEncoding: base64`, without a format |

Everything that 3.1 and 3.2 add on top is outside the subset and fails, among others: type lists and the `null`
type, JSON Schema keywords such as `const`, `$defs`, `prefixItems`, `$id`, `$anchor`, `dependentSchemas`, the
top-level `webhooks` and `jsonSchemaDialect`, `components.pathItems`, the `query` method and `additionalOperations`,
and streaming media types (`itemSchema`, `itemEncoding`, `prefixEncoding`). `$ref` siblings stay forbidden although
3.1 allows them.

### 3.1 File layout

- Contracts go in `services/<service>/systems/<system>/<anyFile>.yaml`. The extension is always `.yaml`; a `.yml`
  file fails the run instead of being ignored. Paths are only allowed in files inside a
  system folder.
- Each system needs a main file `services/<service>/systems/<system>/<system>.yaml` that holds all of the system's
  RPC paths. Raw HTTP paths go into the optional exception file `<system>.http.yaml` next to it (§3.8). No other
  file may hold paths.
- Each service needs `services/<service>/systems/errors.yaml`, which defines `ApiError` (§3.6).
- The generator only reads the `-systems` folder of one service. Files outside it are read only if a `$ref` points
  to them (e.g. `services/common.yaml`). Other services are never read.
- Global shared schemas go only in `services/common.yaml`. Don't redefine them anywhere else; reference them.
- Project-shared schemas go in files ending `-commons.yaml`. The suffix `-common.yaml` is rejected. A schema
  defined there can only be used inside its own directory, and the same name can't be defined twice in that
  directory.
- Schema names must be unique: within one system, each name is defined exactly once across all of the system's
  files (including `<system>.http.yaml`), even if the definitions are identical. Schemas visible to the system
  (from `services/common.yaml`, service-level files and `-commons.yaml` files) count too, so their names can't be
  reused either. Reference the existing schema instead.
- **Shared files contain models only.** Every contract file outside a system folder (`services/common.yaml`,
  `errors.yaml`, `-commons.yaml` files directly in `-systems`, any other `$ref` target outside `-systems`) may
  contain `components.schemas` and nothing else: no `paths`, no other `components` (`parameters`, `responses`,
  `requestBodies`, `headers`, ...). The only exception is `ApiError.x-api-errors` in `errors.yaml` (§3.6).
  Schemas named like a method's schemas (`<Fn>V<N>Params`, `<Fn>V<N>Result`) are not allowed there: they belong
  to their system.
- If you modify a file, bump its `info.version`.

### 3.2 Paths and operations

- The path format is `/<system>/<function-name>.v<N>`, for example `/user/get-by-email.v1`.
  - It has exactly two segments. `<system>` must equal the folder name. Both segments use only `[a-z0-9-]`, and
    `N` is an integer of 1 or more.
  - The version goes at the end of the path and applies to one function. Never use a `/v1/...` prefix.
- **No path parameters.** `{id}`-style templating can't pass the path rule. **No query parameters** either. Inputs
  go in the JSON body.
- Header parameters are allowed for transport data such as client ids (`in: header`).
- Each path has **exactly one** operation, and it must be `post` or `get`. Use `get` only for calls without params
  and only if those are not needed on websockets or MCP. Anything that takes params is a `post`.
- `description` is required.
- `operationId` = camelCase of `<function-name>V<N>`. For example, `get-by-email.v1` becomes `getByEmailV1`.
- Required vendor extensions on every operation:
  - `x-role`: `private` or `public`.
- `/health` is exempt from all of these rules.

### 3.3 Request body (Params)

- Exactly one content type, which defaults to `application/json`. You can override it with
  `x-lint-request-content-type: <mime>` on the operation.
- The schema must be a `$ref` to a schema named `<FunctionName>V<N>Params` (PascalCase), for example
  `GetByEmailV1Params`.

### 3.4 Responses

The response set must be exactly one of these, in any order:

- `200` + `4XX` + `5XX`, or
- `4XX` + `5XX` only (no result), or
- only `200`, with `x-lint-allow-only-200-response: true` on the operation. Use this sparingly, for example for
  webhooks.

The `200` response can take one of these forms:

- `application/json` with a `$ref` to `<FunctionName>V<N>Result`.
- Any other content type without a schema.
- No content.

`4XX` and `5XX` must both be single `application/json` responses whose schema refs are either:

- `ApiError` for both (the classic setup), or
- `ApiClientError` for 4XX and `ApiServerError` for 5XX.

HTTP status semantics follow jonson, which derives the status from the error code (§3.6):

| Status | Meaning |
|---|---|
| 400 | parse error or invalid params |
| 403 | unauthenticated or unauthorized (401 is never used, because it triggers basic auth in browsers) |
| 404 | unknown method only |
| 405 | wrong HTTP method |
| 413 | request too large |
| 429 | too many requests |
| 500 | internal error, and every application error code |

Application meaning goes in the error `code`, never in the HTTP status. Never use 404 for "entity not found". Use
an app error code instead.

Expected business outcomes are results, not errors. Model alternatives as optional keys:

```yaml
GrantAccessV1Result:    # exactly one of the keys is set
  type: object
  properties:
    granted:          { $ref: '#/components/schemas/GrantAccessV1Granted' }
    approvalRequired: { $ref: '#/components/schemas/GrantAccessV1ApprovalRequired' }
```

### 3.5 Schemas

**Top-level component schemas**

- Names are PascalCase, `^[A-Z][a-zA-Z0-9]*$`.
- Each one needs an explicit single `type: object`. The only exception is a string enum, which may be
  `type: string` or have no type.
- An object must have `properties`, unless it is a map (`additionalProperties: true` or
  `additionalProperties: <schema>`) or carries `x-lint-allow-empty-properties: true`.
- A component schema takes no `format`, `contentEncoding`, `items` or constraint (`minLength`, `maxLength`,
  `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `minItems`, `maxItems`, `pattern`): its Go type
  could not carry them. Put them on the properties.
- Return objects, never bare arrays. Wrap lists in a key, for example `{ users: [...] }`.
- A schema name must not clash with a generated identifier of its package (the system type, for example `Role` in
  system `role`, or `<System>Contract`, `New<System>`, `Err<Name>`, enum constants).
- Schema keywords the generator does not map (for example `default`, `oneOf`) fail the run, as do refs other than
  `<file>#/components/schemas/<Name>`. `#/...` is local to the file it appears in.

**Properties**

- Keys are camelCase, `^[a-z][a-zA-Z0-9]*$`. For external payloads like webhooks, you can put
  `x-lint-allow-snake-case: true` on the schema to also allow snake_case.
- Exactly one `type`. Type lists (3.1+) fail.
- **No inline nested objects.** Create a separate named schema and `$ref` it. The escape hatch
  `x-lint-ignore-no-nested-obj: true` exists but should be rare.
- A `$ref` property must not have a sibling `description`.
- `required` may list only keys that exist in `properties`, with no duplicates.
- **No `nullable`.** Model "may be absent" by leaving the key out of `required`.
- Arrays must have `items`, and `minItems` must be ≤ `maxItems`.
- Property and parameter names must not map to a Go name generated code relies on: `JonsonValidate`,
  `JonsonFieldDescriptions`, and `Params` in a params schema (it embeds `jonson.Params`).
- `minimum`/`maximum` (and the 3.1+ `exclusiveMinimum`/`exclusiveMaximum`) must fit the Go type: `int32` bounds
  into int32, `float` bounds into float32, `int64` bounds into ±(2^53−1), the integers a float64 and a JavaScript
  number represent exactly.
- Booleans take no `format`.

**Allowed formats.** Anything else fails:

- integer: `int32`, `int64`
- number: `float`, `double`
- string: `uuid`, `uri`, `hostname`, `ipv4`, `ipv6`, `date`, `date-time`, `time`, `password`, `binary`, and
  `byte` in 3.0 (3.1+: `contentEncoding: base64`)
- `email` is not allowed. Use a plain string.

**Name ↔ type/format rules.** You can skip them per property with `x-lint-ignore-format: true`, but only
sparingly.

| Property name | Must be |
|---|---|
| `uuid` or ends with `Uuid` | `string` / `uuid`. The reverse also holds: a `uuid` format requires this naming. Never use `id` + uuid. |
| ends with `uuids` | forbidden. Use e.g. `roleUuid` (an array of uuids). |
| `ts` or ends with `Ts` | `integer` / `int64`, with an explicit `format: int64` |
| contains `timestamp` | forbidden. Use `...Ts` (e.g. `createdTs`). |
| `time` or ends with `Time` | `string` / `time` |
| `datetime` or ends with `Datetime` | `string` / `date-time` |
| contains `password` or `token` | `string` / `password` |

**Enums**

- String enum values must all use one case style, which is set by the first value: `UPPER_CASE`, `lowercase`,
  `camelCase` or `snake_case`.
- Adding or removing an enum value is a **breaking change**. If the set will grow, model it as an object of
  optional `true` flags instead: `{ user?: true, group?: true }`.

**Prohibited constructs.** These are checked recursively:

- `oneOf`, `anyOf`, `allOf`, `not`, `discriminator`
- `if`/`then`/`else`, `contains`/`minContains`/`maxContains`, `unevaluatedProperties`/`unevaluatedItems`,
  `patternProperties`, `dependencies`, `propertyNames`

Use explicit objects with optional keys, or separate endpoints, instead.

**Examples.** Every schema example and every request and response `example`/`examples` value must validate against its schema and must not
contain properties the schema doesn't declare. A required string must not be `""` and a required uuid must not
be the Nil UUID, because the generated code treats both as missing (§4.4). An example must also decode into the
generated Go type: `int32` values must fit into int32, `float` values into float32, and `byte` / `contentEncoding:
base64` values must be standard base64. A uuid example must use the canonical hyphenated form.

### 3.6 Errors

The error payload follows JSON-RPC:

```txt
{ code: integer, message: string, data?: { path?: string[], details?: ApiError[], debug?: string } }
```

- `ApiError`, `ApiClientError` and `ApiServerError` may have only `code`, `message` and the optional `data` keys.
  `required` is exactly `[code, message]`, `code` is an integer and `message` is a string.
- They only describe error responses, which jonson writes itself (`jonson.Error`), so they are not generated.
  Only responses (`4XX`/`5XX`) may reference them. A model or a request body that references one of them, or a
  schema that leads to one (such as `ApiErrorData`, whose `details` are `ApiError`s), fails the run.
- Declare service-wide error codes in `errors.yaml` under `ApiError.x-api-errors`:

  ```yaml
  x-api-errors:
    - code: 20001
      name: RoleNotFound      # PascalCase, unique
      message: Role not found # non-empty
                              # no httpStatus: application codes are always served as 500
  ```

- `httpStatus` is optional (100–599). If you set it, it must equal the status jonson sends for that code, so only
  the predefined errors below carry one.
- Every `errors.yaml` declares jonson's predefined errors, with exactly these values:

  ```yaml
  x-api-errors:
    - { code: -32700, name: Parse,                  message: Parse error,                        httpStatus: 400 }
    - { code: -32602, name: InvalidParams,          message: Invalid params,                     httpStatus: 400 }
    - { code: -32601, name: MethodNotFound,         message: Method not found,                   httpStatus: 404 }
    - { code: -32603, name: Internal,               message: Internal error,                     httpStatus: 500 }
    - { code: -32000, name: ServerMethodNotAllowed, message: "Server error: method not allowed", httpStatus: 405 }
    - { code: -32001, name: Unauthorized,           message: Not authorized,                     httpStatus: 403 }
    - { code: -32002, name: Unauthenticated,        message: Not authenticated,                  httpStatus: 403 }
    - { code: -32003, name: TooManyRequests,        message: Too many requests,                  httpStatus: 429 }
    - { code: -32004, name: RequestTooLarge,        message: Request too large,                  httpStatus: 413 }
  ```

- Errors that only one system uses go in `x-api-errors` at the **root** of that system's main `<system>.yaml`, and
  nowhere else.
- Codes and names must be unique across the whole service, including the predefined errors. The range `-33000 < code ≤ -32000` is reserved for JSON-RPC and
  jonson. Only the predefined errors above may use it; your own codes must lie outside it.

### 3.7 Versioning, breaking changes, deprecation

- Contracts must never ship breaking changes. Breaking changes include:
  - removing a required key
  - adding or removing an enum value
  - changing a type
- Non-breaking changes include adding a key and removing an optional key.
- For a breaking change, keep `.vN`, add `.v(N+1)`, and maintain both until every consumer has migrated.
- Deprecated operations (`deprecated: true`) need either `x-replaced-by: /<system>/<fn>.v<M>`, or a description
  containing "Replaced by …". `x-replaced-by` may name any method. If it names the same system and function, `M`
  must be greater than the deprecated version `N` (it may skip versions). In a `.http.yaml`, the operation's
  `<fn>` and `<N>` come from its `operationId` (§3.8).
  - Also add `x-deprecation-message` as a single line with no line breaks, and give a removal date
    ("supported until YYYY-MM-DD").

### 3.8 Exception file: raw HTTP handlers

Endpoints that are not remote procedure calls (file downloads, uploads, webhooks with fixed URLs) go into
`services/<service>/systems/<system>/<system>.http.yaml`. They are served by jonson's `HttpRegexpHandler`, not by
the method handler: they cannot be called over rpc, websocket or MCP, nor in-process.

The file is standard OpenAPI, in the service's version. §3.5 (schemas), §3.6 (errors) and §3.7 (versioning) apply unchanged. §3.2–§3.4
are replaced by:

| Rule | Exception file |
|---|---|
| Path | Must start with `/<system>/` and must not end in `.v<N>`, so it can never collide with an RPC path. Literal segments use `[a-z0-9-]`. |
| Path parameters | Allowed. A parameter fills a whole segment (`/<system>/files/{fileUuid}`, not `/files/{fileUuid}.csv`). Every `{name}` needs an `in: path` parameter with `required: true`, and vice versa. |
| Query parameters | Allowed (`in: query`). |
| Header parameters | Allowed (`in: header`), as in §3.2. |
| Parameter schemas | Inline primitives only (`string`, `integer`, `number`, `boolean`), query parameters also arrays of primitives. Names are camelCase, and the name ↔ format rules of §3.5 apply. |
| Methods | Any HTTP method, but exactly one operation per path. |
| Overlap | Two path templates that could match the same URL (e.g. `/files/{fileUuid}` and `/files/latest`) fail the run. jonson's `HttpRegexpHandler` tries its patterns in random order, so overlapping patterns would be served nondeterministically. |
| Request body | Optional and any content type. A JSON body must be a `$ref` to a named schema. |
| `2XX` responses | Free: any content type, with or without a schema. Response keys are `2XX` or explicit `2xx` codes. |
| `4XX`/`5XX` | Still `ApiError` (or `ApiClientError`/`ApiServerError`), because jonson writes errors of raw handlers as JSON too. |
| `operationId` | Still `<fn>V<N>` in camelCase. It defines the method name `<system>/<fn>.v<N>` that the auth client sees in `RpcMeta`. It must not clash with an RPC operation of the same system. |
| `description`, `x-role` | Required, as in §3.2. |

### 3.9 Escape-hatch extensions

The `x-lint-*` extensions switch off exactly the rule they name. Each one has a defined effect on the generated
code:

| Extension | Rule switched off | Effect on generation |
|---|---|---|
| `x-lint-request-content-type` | JSON request body (§3.3) | No params struct. The method reads the body via `jonson.RequireHttpRequest(ctx)`. |
| `x-lint-allow-only-200-response` | response set (§3.4) | Same as `200` + `4XX` + `5XX`. |
| `x-lint-allow-empty-properties` | object needs `properties` (§3.5) | Empty struct. |
| `x-lint-allow-snake-case` | camelCase keys (§3.5) | `json` tags keep the snake_case key, Go field names are PascalCase. |
| `x-lint-ignore-no-nested-obj` | no inline nested objects (§3.5) | The inline object becomes a named type `<Parent><Key>`. |
| `x-lint-ignore-format` | name ↔ format rules (§3.5) | The type is mapped from `type`/`format` as usual. |

### 3.10 Checklist for a new endpoint

RPC endpoint:

1. Add the path `/<system>/<fn>.v1` to `<system>.yaml`.
2. Use `post`, or `get` only if absolutely necessary and if it has no params. Remember: `get` won't be available
   on websockets or MCP. Set `description`, `operationId: <fn>V1` and `x-role`.
3. Point `requestBody` at `<Fn>V1Params` and `200` at `<Fn>V1Result`.
4. Point `4XX` and `5XX` at `ApiError`, or at `ApiClientError` and `ApiServerError`.
5. Make all schemas named, flat and `$ref`-linked, with camelCase keys, allowed formats only and naming rules
   applied.
6. Register any new error codes in `x-api-errors` (outside the reserved range) and bump `info.version`.
7. Run `generate` and fix every convention error it reports.

Raw HTTP endpoint: only if it cannot be an RPC endpoint (it must write a non-JSON body or needs a fixed URL). Add
the path to `<system>.http.yaml` following §3.8, then continue with steps 4–7.

## 4. Generated code: RPC methods

The output layout below `-out` is fixed:

```txt
<out>/                       e.g. ./internal
  systems/<system>/          package <system>     lower camel (§4.1), one per system folder, incl. its -commons.yaml
  models/globals/            package globals      schemas from $ref targets outside -systems (e.g. services/common.yaml)
  models/common/             package common       schemas and error codes from errors.yaml, -commons.yaml files directly in -systems
```

- Shared models live **next to** `systems/`, not inside it, so no system name can clash with them. Folder and
  package names are identical and idiomatic.
- `models/globals` and `models/common` are shared across the code base (§4.6).
- The import paths are built from the module path in the `go.mod` that contains `-out`.
- In every folder, the generator owns exactly one file, `jonson.openapi.gen.go`. It never touches, moves or
  deletes other files, so handwritten code can live next to it. A folder whose contract is gone keeps its files,
  and the generator reports it.

`jonson.openapi.gen.go` has the header `// Code generated by jonson-openapi; DO NOT EDIT.` In a system folder, it
contains the following, plus the code of §5 if the system has an exception file.

### 4.1 System type and package

- The system type is the PascalCase of the folder name (`access-control` becomes `AccessControl`), so
  `RegisterSystem` serves it under `/<system>/...`.
- The package name follows `cmd/generate`: lower camel of the type name (`accessControl`).
- The generator declares the interface (§4.2), not the struct. The struct and its fields belong to the implementer.

### 4.2 Contract interface

```go
type UserContract interface {
    // GetByEmailV1 <operation description>
    GetByEmailV1(ctx *jonson.Context, _ *jonson.Private, _ jonson.HttpPost, p *GetByEmailV1Params) (*GetByEmailV1Result, error)
}

var _ UserContract = (*User)(nil)
```

- One method per path, named `<FunctionName>V<N>` (the PascalCase operationId).
- Signature mapping:

| Contract | Go |
|---|---|
| `x-role: private` | `*jonson.Private` argument |
| `x-role: public` | `*jonson.Public` argument |
| `get` | `jonson.HttpGet` argument |
| `post` | `jonson.HttpPost` argument |
| request body | `*<Fn>V<N>Params` as last argument |
| no request body | no params argument |
| `200` with `<Fn>V<N>Result` | returns `(*<Fn>V<N>Result, error)` |
| no `200`, or `200` without JSON schema | returns `error` |

- The signature is a fixed list, in this order: `ctx`, role (`*jonson.Private` or `*jonson.Public`), HTTP method
  (`jonson.HttpGet` or `jonson.HttpPost`), params (if any). No other arguments.
- Everything else (database, time, logger and so on) is fetched inside the method with `Require*(ctx)`.
- The compile-time assertion `var _ <System>Contract = (*<System>)(nil)` is what enforces the contract.
- A system whose main file has no paths but which has a `.http.yaml` gets no contract interface, and `-stubs` writes no `<system>.go` for it.
- `deprecated: true` adds a `// Deprecated: <x-deprecation-message>` comment.

### 4.3 Types

- Every component schema defined in a loaded file becomes a named Go type (whether or not a path uses it), and every property a field
  with a `json` tag equal to the property key.
- `<Fn>V<N>Params` embeds `jonson.Params` as its first field.
- Type mapping:

| OpenAPI | Go |
|---|---|
| `string` / `uuid` | `uuid.UUID` of the standard library package `uuid` |
| `string` (any other format, incl. `date`, `date-time`, `time`, `password`) | `string` |
| `string` / `byte` (3.0), `string` + `contentEncoding: base64` (3.1+) | `[]byte` |
| `integer` / `int32` | `int32` |
| `integer` / `int64`, or no format | `int64` |
| `number` / `float` | `float32` |
| `number` / `double`, or no format | `float64` |
| `boolean` | `bool` |
| `array` | `[]T` (`[]*T` for struct items) |
| `additionalProperties: <schema>` | `map[string]T` |
| `additionalProperties: true` | `map[string]any` |
| `$ref` | the referenced named type, as a pointer if it is a struct |
| string enum | `type X string`, one constant per value (`X<Value>`) and an `IsValid() bool` method |

- Required keys are plain values. Optional keys are pointers with `,omitempty`. Slices and maps are not pointers;
  optional ones get `,omitempty`.
- An object of optional `true` flags (§3.5, enums) is an ordinary struct of `*bool`.
- Schema and property `description`s become Go doc comments. `cmd/generate` then turns the field comments into MCP
  descriptions (`jonson.descriptions.gen.go`), so the generator does not write field descriptions itself.
- The parameter `description`s of raw HTTP handlers become the doc comments of the `<Fn>V<N>HttpParams` fields.

**Method descriptions.** The operation `description`s are the MCP tool descriptions, word for word.
`jonson.openapi.gen.go` declares them on the system type, with a compile-time check against
`jonson.MethodDescriber`:

```go
func (*Role) JonsonMethodDescriptions() map[string]string {
    return map[string]string{
        "role/assign.v1": "Assigns a role to an account.",
    }
}

var _ jonson.MethodDescriber = (*Role)(nil)
```

The contract is the only source: doc comments on the implementation methods do not change the MCP descriptions.
- Shared schemas go into `models/globals` or `models/common` (layout above), schemas of a system's own
  `-commons.yaml` files into the system package. System code imports the shared packages. A schema is generated
  exactly once.

### 4.4 Validation

Every generated struct, named map and `<Fn>V<N>HttpParams` gets the rules of the contract as the unexported
method `jonsonOpenapiValidate(v *jonson.Validator)`. It calls `v.Path(<key>)` for **every** field, so it passes
`MissingFieldValidationLevel`. It checks:

- `required`: the value is set (pointer not nil, the string not empty, the `uuid.UUID` not the zero value, so the
  Nil UUID `00000000-0000-0000-0000-000000000000` does not count as set). Required integers, numbers and
  booleans are plain values, not pointers, so a missing one arrives as `0` or `false` and cannot be told apart
  from a sent `0` or `false`: the rule is not enforced for them. If the difference matters, make the field optional
  (a pointer) and check it in `JonsonValidate`.
- `enum`: the value is one of the constants.
- `minLength`/`maxLength`, `minimum`/`maximum`, `minItems`/`maxItems`, `pattern`.
- `format: date`, `date-time`, `time`: the value parses as RFC 3339 `full-date`, `date-time` and `full-time`.
  `full-time` needs an offset (`12:30:00Z`, `12:30:00.5+02:00`); `12:30:00` is rejected.

A `format: uuid` value is checked while decoding, by `uuid.UUID`'s `UnmarshalText`, which accepts the forms of
`uuid.Parse`. If the JSON body contains a malformed uuid, decoding fails and the client gets a generic
`jonson.ErrInvalidParams`, without a path and without the other validation errors of the request. `enum`,
`minLength`/`maxLength` and `pattern` are not allowed on `format: uuid`.
- nested structs: `v.Path(<key>).Validate(...)`.

Failures use `jonson.ErrInvalidParams.Code`. Fields without constraints use `Skip()`.

`JonsonValidate`, the method jonson calls, belongs to the engineers. Rules the contract cannot express go into
one of two places, depending on what they are about:

| Rule is about… | Where | Applies |
|---|---|---|
| one endpoint ("for `create.v1`, every permission is listed once") | the `JonsonValidate` of the endpoint's `<Fn>V<N>Params` or `<Fn>V<N>HttpParams`, in the endpoint file `<fn>.v<N>.go`, right above the method | that endpoint only; nested fields are reachable as `v.Path("validity", "validFromDatetime")` |
| a model ("a validity starts before it ends") | the model's `JonsonValidate` in `validate.models.go` of the model's package (`systems/<system>`, `models/common` or `models/globals`) | everywhere the model is used: the contract's rules of each parent call `v.Path(<key>).Validate(...)`, which runs it |

Params are never shared: every endpoint has its own `<Fn>V<N>Params` (§3.3). Models are.

- **Endpoint params.** The stub of every endpoint (§8) contains the params' `JonsonValidate`, which calls
  `p.jonsonOpenapiValidate(v)`, above the method. The engineer adds the endpoint's rules there. Within the same
  run, the generator counts it as handwritten, so no default is generated for it, and there is never a clash.
- **Models.** `jonson.openapi.gen.go` contains a default `JonsonValidate` that only calls
  `jonsonOpenapiValidate(v)`. To add a model rule, write the model's `JonsonValidate` in `validate.models.go` of
  its package and run `go generate`: the default is then no longer generated. (Until then, the package has two
  `JonsonValidate` methods and does not compile. The generator only parses files, so it is not affected.)

```go
// role/create.v1.go (from the stub): an endpoint rule
func (p *CreateV1Params) JonsonValidate(v *jonson.Validator) {
    p.jonsonOpenapiValidate(v)
    seen := map[common.Permission]bool{}
    for i, perm := range p.Permissions {
        v.Path("permissions", v.Index(i)).Check(!seen[perm], "is listed twice")
        seen[perm] = true
    }
}

// models/common/validate.models.go: a model rule
func (p *Validity) JonsonValidate(v *jonson.Validator) {
    p.jonsonOpenapiValidate(v)
    // ... validFromDatetime must be before validUntilDatetime
}
```

- The generator recognizes a handwritten `JonsonValidate` in any non-test, non-generated (`*.gen.go`) file of the
  package; `validate.models.go` is the convention, not a requirement.
- A handwritten `JonsonValidate` must have the signature `JonsonValidate(v *jonson.Validator)`, so it implements
  `jonson.ValidatedParams`. Otherwise the run fails.
- A handwritten `JonsonValidate` must call `<receiver>.jonsonOpenapiValidate(<validator>)` as a statement of its
  body: not behind a branch, not in a closure, not on another value. Otherwise the run fails
  (`<file>#<Type>.JonsonValidate: a handwritten JonsonValidate must call jonsonOpenapiValidate(v) on its receiver …`),
  so the contract's rules cannot be dropped by accident.

### 4.5 Errors

- `errors.yaml` (`ApiError.x-api-errors`) produces the error variables in `models/common`. Each system's root
  `x-api-errors` produces the same in the system package:

  ```go
  var ErrRoleNotFound = &jonson.Error{Code: 20001, Message: "Role not found"}
  ```

- The predefined jonson errors (§3.6) are **not** redeclared: they are `jonson.Err<Name>`. The generator checks
  that their code, message and `httpStatus` match jonson exactly, and fails otherwise.
- An application error with `httpStatus` other than 500 fails the run (jonson serves all application codes as 500).

### 4.6 Shared model packages

`models/globals` and `models/common` hold the generated shared models and errors. Handwritten code may live next to
them, e.g. mapper functions or variables shared across the code base.

The one rule: they must not import anything under `<out>/systems/`. Models are used by systems, never the other
way round. `generate` parses every non-test `.go` file in both folders and fails the run (like a contract
violation, §1) if a file imports a system package.

## 5. Generated code: raw HTTP handlers

For a system with a `<system>.http.yaml` (§3.8), `jonson.openapi.gen.go` additionally contains:

```go
type FilesHttpContract interface {
    // DownloadV1 <operation description>
    DownloadV1(ctx *jonson.Context, _ *jonson.Private, w *jonson.HttpResponseWriter, p *DownloadV1HttpParams) error
}

var _ FilesHttpContract = (*FilesHttp)(nil)

type DownloadV1HttpParams struct {
    FileUuid string  // path
    Format   *string // query, optional
}

func RegisterFilesHttp(h *jonson.HttpRegexpHandler, impl FilesHttpContract) { /* see below */ }
```

- **Separate type.** Raw handlers are implemented on `<System>Http`, never on the system type. `RegisterSystem`
  registers every method named `<Name>V<N>` of the system type as RPC, so a raw handler there would be exposed
  as an RPC method. `cmd/generate` only reads the receiver named after the package, so it ignores `<System>Http`.
- **Interface.** `<System>HttpContract` has one method per path, named after the operationId like in §4.2.
- **Fixed signature**, in this order: `ctx`, role (`*jonson.Private` or `*jonson.Public`),
  `*jonson.HttpResponseWriter`, `*<Fn>V<N>HttpParams` (if the operation has parameters or a JSON body). The method
  returns `error`. Everything else, including `*jonson.HttpRequest` for non-JSON bodies, comes from `Require*(ctx)`.
- **Params struct.** `<Fn>V<N>HttpParams` holds one field per path and query parameter (types as in §4.3, optional
  query parameters as pointers) and, for a JSON body, a field `Body` of the referenced schema type. It does not
  embed `jonson.Params`. Header parameters are read via `jonson.RequireHttpRequest(ctx)`.
- **Registration.** Steps 3 and 4 below are one call per handler, `p := jonsonOpenapiParams(ctx, parts, r,
  &<Fn>V<N>HttpParams{})`: a generic helper of the generated file that parses, panics with the parse errors,
  validates and panics with the validation errors. `Register<System>Http` calls `h.RegisterRegexp` once per path, with an anchored regexp derived
  from the template (each parameter becomes `([^/]+)`), and `.WithRpcMethod("<system>/<fn>.v<N>")`. The generated
  handler func:
  1. rejects a wrong HTTP method with `jonson.ErrServerMethodNotAllowed` (`HttpRegexpHandler` does not check the
     method itself),
  2. enforces `x-role` with `jonson.RequirePrivate(ctx)` or `jonson.RequirePublic(ctx)`,
  3. parses the path parameters from `HttpRegexpMatchedParts`, the query parameters and the JSON body (unknown
     fields rejected), with the generated method `<Fn>V<N>HttpParams.jonsonOpenapiParse(ctx, parts, r)`, which
     lives next to the params struct and can be tested on its own. This step owns presence and conversion: a missing required query parameter or
     body is "is required", a value that does not convert (`uuid.Parse`, `strconv`) is "must be a valid …", and a
     body that is not exactly one JSON value (trailing data after it included) is "is not valid JSON for <Schema>". All
     of them are reported together, before validation runs. Path parameters are always present: the pattern
     only matches non-empty segments, but a required uuid parameter that is the Nil UUID is "is required", as in a
     JSON body,
  4. validates the converted values with `<Fn>V<N>HttpParams.JonsonValidate` (§4.4). It checks only
     the constraints of present values (`enum`, `minimum`, `pattern` …), not presence, so nothing is checked
     twice. Failures are `jonson.ErrInvalidParams` with `data.path` set to the parameter name, or `body.<key>` for
     body fields,
  5. calls the implementation and panics with a returned error, which jonson turns into a JSON error response.
     If the implementation has already written the body, jonson drops the error.
- **Compile-time check.** Both the assertion and `Register<System>Http(h, impl)` fail to compile if the
  implementation drifts from the contract.
- **Wiring** stays explicit, next to the other handlers:

  ```go
  files.RegisterFilesHttp(regexpHandler, &files.FilesHttp{})
  ```

## 6. Ignored contract parts

- `/health`.
- `4XX`/`5XX` responses: `jonson.Error` already has the `ApiError` shape. `ApiError`, `ApiClientError`,
  `ApiServerError` and the schemas only they reference (e.g. `ApiErrorData`) are not generated.
- RPC header parameters: read via `jonson.RequireHttpRequest(ctx)`.
- `2XX` responses of raw HTTP handlers: the implementation writes them itself.
- `info`, `servers` (beyond the checks of §3).

## 7. Interplay with cmd/generate

The `generate` directive goes once into the `internal` package of the server:

```go
// internal/generate.go
package internal

//go:generate go run github.com/doejon/jonson/cmd/openapi generate -systems ../../api/services/access/systems -out .
```

Every `jonson.openapi.gen.go` (systems and models) carries the directive for `cmd/generate`:

```go
//go:generate go run github.com/doejon/jonson/cmd/generate
```

So one `go generate ./...` runs both: `go generate` handles `internal` before its subfolders. `go generate` lists
the packages before it runs anything, so in a fresh repository, packages created by the first run are only
handled by a second `go generate ./...`.

`cmd/generate` reads the implementation (which uses the generated types) and writes the procedure calls,
providers and field descriptions as before, in the models packages too. It picks up the field doc comments of the
generated types.

The only method `jonson.openapi.gen.go` declares on the system type is `JonsonMethodDescriptions` (§4.3).
`cmd/generate` writes its own `JonsonMethodDescriptions` from the doc comments of the methods unless the type
already declares one in another file of the package. So a contract-first system keeps the contract's descriptions,
and systems without a contract work as before.

## 8. Implementation stubs

With `-stubs`, the generator writes stub files **only if they do not exist**. Handwritten code is never
overwritten.

Every endpoint gets its own implementation file and test file. Their base name is the endpoint's method name
without the system, `<fn>.v<N>` (for example `role/assign.v1` → `role/assign.v1.go`, `role/assign.v1_test.go`):

- `<out>/systems/<system>/<system>.go`: the system struct and `New<System>()`.
- `<out>/systems/<system>/<fn>.v<N>.go`: the stub of one RPC method (§4.2), preceded by the `JonsonValidate` of
  its `<Fn>V<N>Params`, if it has params (§4.4).
- `<out>/systems/<system>/<system>.http.go`, only if the system has an exception file: `type <System>Http struct{}`.
- `<out>/systems/<system>/<fn>.v<N>.go` for every raw HTTP handler (§5), with the `JonsonValidate` of its
  `<Fn>V<N>HttpParams`, if it has params. Its `operationId` defines `<fn>.v<N>`, and it
  never clashes with an RPC method of the same system.
- `<out>/systems/<system>/<fn>.v<N>_test.go` for every endpoint: `func Test<Fn>V<N>(t *testing.T)` that calls
  `t.Skip("not implemented")`.

A method stub's doc comment refers to the contract method instead of copying its description, so the two can
never differ: `// AssignV1 implements [RoleContract.AssignV1].` (`[RoleHttpContract.<Fn>V<N>]` for raw HTTP
handlers). gopls and pkg.go.dev render it as a link to the contract's doc comment.

Every stub's body is `panic("not implemented")`. jonson turns the panic into an error response, so an
unimplemented method fails loudly instead of returning a plausible result.

Before writing, the generator parses the handwritten files of the package (all `.go` files except `*.gen.go`). A
stub is skipped if its file exists, or if its type, method (`<System>.<Fn>V<N>`) or test function is already
declared in any file. So handwritten code can be moved or renamed freely, and endpoints added to the contract
later get their stubs on the next run. Methods whose stub was skipped and that are still missing are reported by
the compiler (§4.2, §5).

## 9. Contract scaffolding

`scaffold` creates the contract files a new service or system needs. The output must pass `generate` (including
all checks of §3) without edits.

- It **never overwrites** an existing file. An existing file is reported as `exists, skipped` and the run
  continues. Existing files are never merged or updated either. `generate` reports drift in the predefined
  errors (§4.5).
- It prints every file it creates or skips.
- Files are written with the version given with `-openapi`, else the one of an existing `errors.yaml`, else `openapi: 3.1.1`. The templates use no
  version-specific keywords, so they are the same for every version.

### 9.1 Service: `<systems>/errors.yaml`

It is always created (if missing) and contains:

- `ApiError` with exactly `code` (integer), `message` (string) and `data` (`$ref` to `ApiErrorData`), with
  `required: [code, message]`.
- `ApiErrorData` with `path` (string array), `details` (array of `$ref` `ApiError`) and `debug` (string). It is a
  separate schema because §3.5 forbids inline nested objects.
- `ApiError.x-api-errors` with the nine predefined jonson errors (§3.6). Their values are taken from jonson's
  `Err*` variables and `HttpStatusCode()` at build time, not hard-coded twice, so they cannot drift from jonson.
- `info.version: 1.0.0`.

### 9.2 System: `<systems>/<system>/<system>.yaml`

It is only created with `-system` and contains one sample endpoint as a template, which follows every rule of §3:

```yaml
openapi: 3.1.1
info:
  title: <system>
  version: 1.0.0
paths:
  /<system>/get-by-uuid.v1:
    post:
      description: Returns a <system> entity by its uuid.
      operationId: getByUuidV1
      x-role: private
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: '#/components/schemas/GetByUuidV1Params' }
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema: { $ref: '#/components/schemas/GetByUuidV1Result' }
        4XX:
          description: Client error
          content:
            application/json:
              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }
        5XX:
          description: Server error
          content:
            application/json:
              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }
components:
  schemas:
    GetByUuidV1Params:
      type: object
      required: [uuid]
      properties:
        uuid: { type: string, format: uuid }
    GetByUuidV1Result:
      type: object
      required: [uuid]
      properties:
        uuid: { type: string, format: uuid }
```

- `-system` creates `errors.yaml` (§9.1) as well, if it is missing.

### 9.3 Exception file: `<systems>/<system>/<system>.http.yaml`

It is only created with `-http` and contains one sample download endpoint, which follows §3.8:

```yaml
openapi: 3.1.1
info:
  title: <system> http
  version: 1.0.0
paths:
  /<system>/files/{fileUuid}:
    get:
      description: Downloads a file by its uuid.
      operationId: downloadFileV1
      x-role: private
      parameters:
        - { name: fileUuid, in: path, required: true, schema: { type: string, format: uuid } }
      responses:
        '200':
          description: The file
          content:
            application/octet-stream: {}
        4XX:
          description: Client error
          content:
            application/json:
              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }
        5XX:
          description: Server error
          content:
            application/json:
              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }
```

## 10. Out of scope

- Client generation.
- Detecting implemented methods that are not in the contract.
- Per-error HTTP statuses (would need a status field on `jonson.Error`).
- Raw regexps in the exception file (e.g. an `x-regexp` field). Path templates cover downloads, uploads and
  webhooks. Add it when a URL cannot be expressed as a template.
- More than one HTTP method on one raw path. It would need a generated dispatcher. Add it when a real endpoint
  needs it.

## 11. Acceptance

- A `testdata/` contract tree that covers every row of §4.2, §4.3 and §5, all validation rules, both error files, a
  `-commons.yaml` schema and an exception file.
- Golden-file test: the generated output equals the checked-in expectation.
- Compile test: the golden output builds together with a minimal implementation, and the build fails when an RPC
  method or a raw HTTP handler is missing or has the wrong signature.
- Runtime test via `jonsontest`: a generated system registers, serves a call and rejects invalid params with the
  expected paths.
- Runtime test for raw HTTP handlers: a generated handler serves a request, rejects a wrong HTTP method, rejects an
  unauthorized caller, and rejects an invalid path or query parameter with the expected path.
- One failing `testdata/` case per rule of §3 (e.g. `oneOf`, an unknown format, a duplicate schema name, a reserved
  code outside the predefined list, an overlapping raw path), each with the expected error. A tree with several
  violations reports all of them.
- Shared model packages: a failing case for a handwritten import of a system package (§4.6), one failing contract
  case per forbidden part of a shared file (§3.1), and a passing case with a handwritten mapper function and
  variable next to the generated file.
- Layout test: the output tree matches §4, a handwritten file in every output folder survives a second run
  unchanged, and the generated imports use the module path of `go.mod`.
- One case per `x-lint-*` extension, checking both that the rule is skipped and the generated code.
- Scaffold round trip: `scaffold -system -http` into an empty folder, then `generate -stubs`, then `go build`
  succeeds. A second `scaffold` run changes no files.
