package main

import (
	"bytes"
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "update the golden files")

// module creates a Go module using the local jonson and returns its folder
func module(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	gomod := "module example.com/x\n\ngo 1.27\n\nrequire github.com/doejon/jonson v0.0.0\n\nreplace github.com/doejon/jonson => " + root + "\n"
	write(t, filepath.Join(dir, "go.mod"), gomod)
	sum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "go.sum"), string(sum))
	return dir
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gen(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String() + stderr.String()
}

func goCmd(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// tree returns all files below dir: relative path -> content
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	for rel, content := range tree(t, from) {
		write(t, filepath.Join(to, rel), content)
	}
}

const fullSystems = "testdata/full/services/access/systems"

// TestGoldenVersions converts the 3.0 fixture to 3.1 and 3.2: the generated code must not change
func TestGoldenVersions(t *testing.T) {
	to31 := strings.NewReplacer(
		"openapi: 3.0.3", "openapi: <v>",
		"minimum: 0, exclusiveMinimum: true", "exclusiveMinimum: 0",
		"format: byte", "contentEncoding: base64",
		"maximum: 1, example: 0.5", "maximum: 1, examples: [0.5]",
	)
	for _, v := range []string{"3.1.1", "3.2.0"} {
		t.Run(v, func(t *testing.T) {
			mod := module(t)
			systems := filepath.Join(mod, "services")
			for rel, content := range tree(t, "testdata/full/services") {
				converted := strings.ReplaceAll(to31.Replace(content), "<v>", v)
				if strings.Contains(converted, "3.0.3") || strings.Contains(converted, "format: byte") || strings.Contains(converted, "exclusiveMinimum: true") {
					t.Fatalf("%s: not fully converted", rel)
				}
				write(t, filepath.Join(systems, rel), converted)
			}
			out := filepath.Join(mod, "internal")
			if code, msg := gen(t, "generate", "-systems", filepath.Join(systems, "access", "systems"), "-out", out); code != 0 {
				t.Fatalf("generate failed: %s", msg)
			}
			got, want := tree(t, out), tree(t, "testdata/full/golden")
			if len(got) != len(want) {
				t.Fatalf("got %d files, want %d", len(got), len(want))
			}
			for rel, content := range want {
				if got[rel] != content {
					t.Errorf("%s differs from the 3.0 golden file", rel)
				}
			}
		})
	}
}

func TestGolden(t *testing.T) {
	mod := module(t)
	out := filepath.Join(mod, "internal")
	if code, msg := gen(t, "generate", "-systems", fullSystems, "-out", out); code != 0 {
		t.Fatalf("generate failed: %s", msg)
	}
	got := tree(t, out)
	golden := "testdata/full/golden"
	if *update {
		os.RemoveAll(golden)
		for rel, content := range got {
			write(t, filepath.Join(golden, rel), content)
		}
	}
	want := tree(t, golden)
	for rel, content := range want {
		if got[rel] != content {
			t.Errorf("%s differs from the golden file (run go test -update)", rel)
		}
	}
	for rel := range got {
		if _, ok := want[rel]; !ok {
			t.Errorf("unexpected file %s", rel)
		}
	}

	// deterministic
	out2 := filepath.Join(module(t), "internal")
	gen(t, "generate", "-systems", fullSystems, "-out", out2)
	for rel, content := range tree(t, out2) {
		if got[rel] != content {
			t.Errorf("%s is not deterministic", rel)
		}
	}
}

// TestBuildAndRun builds the generated code with an implementation and runs the runtime tests
func TestBuildAndRun(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the go tool")
	}
	mod := module(t)
	out := filepath.Join(mod, "internal")
	// the implementation comes first: generate must see its handwritten JonsonValidate
	copyDir(t, "testdata/full/impl/access-control", filepath.Join(out, "systems", "access-control"))
	copyDir(t, "testdata/full/impl/account", filepath.Join(out, "systems", "account"))
	if code, msg := gen(t, "generate", "-systems", fullSystems, "-out", out); code != 0 {
		t.Fatalf("generate failed: %s", msg)
	}
	if gen := read(t, filepath.Join(out, "systems", "access-control", genFile)); strings.Contains(gen, "func (p *GrantAccessV1Params) JonsonValidate") {
		t.Fatal("the default JonsonValidate is generated although a handwritten one exists")
	}
	if msg, err := goCmd(t, mod, "vet", "./..."); err != nil {
		t.Fatalf("vet failed: %s", msg)
	}
	if msg, err := goCmd(t, mod, "test", "-count=1", "./..."); err != nil {
		t.Fatalf("runtime tests failed: %s", msg)
	}
	// cmd/generate works on top of the generated code
	if msg, err := goCmd(t, mod, "generate", "./..."); err != nil {
		t.Fatalf("go generate failed: %s", msg)
	}
	if msg, err := goCmd(t, mod, "build", "./..."); err != nil {
		t.Fatalf("build after go generate failed: %s", msg)
	}

	// drift: a missing method and a wrong signature fail to compile
	impl := filepath.Join(out, "systems", "access-control", "access-control.go")
	orig, _ := os.ReadFile(impl)
	for name, mutate := range map[string]func(string) string{
		"missing method": func(s string) string {
			return strings.Replace(s, "func (a *AccessControl) PingV1", "func (a *AccessControl) pingV1", 1)
		},
		"wrong signature": func(s string) string {
			return strings.Replace(s, "p *ExportGrantV1HttpParams) error", "p *ExportGrantV1HttpParams) (int, error)", 1)
		},
	} {
		write(t, impl, mutate(string(orig)))
		os.Remove(filepath.Join(out, "systems", "access-control", "runtime_test.go"))
		if msg, err := goCmd(t, mod, "build", "./..."); err == nil {
			t.Errorf("%s: build should fail", name)
		} else if !strings.Contains(msg, "does not implement") {
			t.Errorf("%s: unexpected build error: %s", name, msg)
		}
	}
}

func TestScaffoldRoundTrip(t *testing.T) {
	mod := module(t)
	systems := filepath.Join(mod, "api", "services", "access", "systems")
	out := filepath.Join(mod, "internal")
	if code, msg := gen(t, "scaffold", "-systems", systems, "-system", "access-group", "-http"); code != 0 {
		t.Fatalf("scaffold failed: %s", msg)
	}
	before := tree(t, systems)
	if code, msg := gen(t, "scaffold", "-systems", systems, "-system", "access-group", "-http"); code != 0 || strings.Count(msg, "exists, skipped") != 3 {
		t.Fatalf("second scaffold: %d %s", code, msg)
	}
	if after := tree(t, systems); len(after) != len(before) {
		t.Fatal("second scaffold changed files")
	}
	if code, msg := gen(t, "generate", "-systems", systems, "-out", out, "-stubs"); code != 0 {
		t.Fatalf("generate failed: %s", msg)
	}
	if testing.Short() {
		return
	}
	sysDir := filepath.Join(out, "systems", "access-group")
	for _, f := range []string{"access-group.go", "get-by-uuid.v1.go", "get-by-uuid.v1_test.go",
		"access-group.http.go", "download-file.v1.go", "download-file.v1_test.go"} {
		if _, err := os.Stat(filepath.Join(sysDir, f)); err != nil {
			t.Errorf("stub %s missing", f)
		}
	}
	if msg, err := goCmd(t, mod, "vet", "./..."); err != nil {
		t.Fatalf("vet failed: %s", msg)
	}

	// handwritten code survives, stubs are not rewritten
	stub := filepath.Join(sysDir, "get-by-uuid.v1.go")
	if !strings.Contains(read(t, stub), `panic("not implemented")`) {
		t.Fatal("stub does not panic")
	}
	// the stubs hold the JonsonValidate of the endpoints' params, so no default is generated for them
	genOut := read(t, filepath.Join(sysDir, genFile))
	for stubFile, params := range map[string]string{"get-by-uuid.v1.go": "GetByUuidV1Params", "download-file.v1.go": "DownloadFileV1HttpParams"} {
		decl := "func (p *" + params + ") JonsonValidate(v *jonson.Validator) {\n\tp.jonsonOpenapiValidate(v)\n}"
		if !strings.Contains(read(t, filepath.Join(sysDir, stubFile)), decl) {
			t.Errorf("%s: no JonsonValidate for %s:\n%s", stubFile, params, read(t, filepath.Join(sysDir, stubFile)))
		}
		if strings.Contains(genOut, "func (p *"+params+") JonsonValidate") {
			t.Errorf("the default JonsonValidate of %s is generated although the stub has one", params)
		}
	}
	// the stub refers to the contract's doc comment instead of copying the description
	if !strings.Contains(read(t, stub), "// GetByUuidV1 implements [AccessGroupContract.GetByUuidV1].\n") {
		t.Fatalf("stub comment:\n%s", read(t, stub))
	}
	common := filepath.Join(out, "models", "common", "mapper.go")
	write(t, stub, strings.Replace(read(t, stub), `panic("not implemented")`, `return nil, nil`, 1))
	write(t, common, "package common\n\nvar DefaultLocale = \"en\"\n\nfunc Map(s string) string { return s }\n")
	edited := tree(t, out)
	if code, msg := gen(t, "generate", "-systems", systems, "-out", out, "-stubs"); code != 0 {
		t.Fatalf("second generate failed: %s", msg)
	}
	for rel, content := range tree(t, out) {
		if edited[rel] != content {
			t.Errorf("%s changed on the second run", rel)
		}
	}

	// an endpoint added later is stubbed; one whose method and test live in another file is not
	main := filepath.Join(systems, "access-group", "access-group.yaml")
	contract := read(t, main)
	ren := strings.NewReplacer("GetByUuid", "FindByUuid", "getByUuid", "findByUuid", "get-by-uuid", "find-by-uuid").Replace
	head, rest, _ := strings.Cut(contract, "paths:\n")
	paths, schemas, _ := strings.Cut(rest, "components:\n  schemas:\n")
	write(t, main, head+"paths:\n"+paths+ren(paths)+"components:\n  schemas:\n"+schemas+ren(schemas))
	os.Rename(filepath.Join(sysDir, "download-file.v1.go"), filepath.Join(sysDir, "files.go"))
	os.Rename(filepath.Join(sysDir, "download-file.v1_test.go"), filepath.Join(sysDir, "files_test.go"))
	if code, msg := gen(t, "generate", "-systems", systems, "-out", out, "-stubs"); code != 0 {
		t.Fatalf("third generate failed: %s", msg)
	}
	for f, want := range map[string]bool{"find-by-uuid.v1.go": true, "find-by-uuid.v1_test.go": true, "download-file.v1.go": false, "download-file.v1_test.go": false} {
		if _, err := os.Stat(filepath.Join(sysDir, f)); (err == nil) != want {
			t.Errorf("%s: exists = %v, want %v", f, err == nil, want)
		}
	}
	if msg, err := goCmd(t, mod, "vet", "./..."); err != nil {
		t.Fatalf("vet after adding an endpoint failed: %s", msg)
	}

	// orphaned systems are reported, not deleted
	write(t, filepath.Join(out, "systems", "old", genFile), "package old\n")
	if code, msg := gen(t, "generate", "-systems", systems, "-out", out); code != 0 || !strings.Contains(msg, "has no contract anymore") {
		t.Fatalf("orphan: %d %s", code, msg)
	}

	// the shared model packages must not import systems
	write(t, common, "package common\n\nimport _ \"example.com/x/internal/systems/access-group\"\n")
	if code, msg := gen(t, "generate", "-systems", systems, "-out", out); code != 1 || !strings.Contains(msg, "must not import the system package") {
		t.Fatalf("model import: %d %s", code, msg)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const extraSchemas = `
    Extra:
      type: object
      properties:
`

func TestViolations(t *testing.T) {
	base := func() map[string]string {
		return map[string]string{
			"errors.yaml":         errorsYaml("3.0.3"),
			"role/role.yaml":      systemYaml("role", "3.0.3"),
			"role/role.http.yaml": httpYaml("role", "3.0.3"),
		}
	}
	rep := func(file, old, new string) func(map[string]string) {
		return func(m map[string]string) {
			if !strings.Contains(m[file], old) {
				t.Fatalf("%s does not contain %q", file, old)
			}
			m[file] = strings.Replace(m[file], old, new, 1)
		}
	}
	// prop adds a property to an extra schema of role.yaml
	prop := func(yaml string) func(map[string]string) {
		return func(m map[string]string) {
			m["role/role.yaml"] += extraSchemas + "        " + yaml + "\n"
		}
	}
	// ver moves every file to another OpenAPI version, then applies the other mutations
	ver := func(v string, then ...func(map[string]string)) func(map[string]string) {
		return func(m map[string]string) {
			for k := range m {
				m[k] = strings.ReplaceAll(m[k], "openapi: 3.0.3", "openapi: "+v)
			}
			for _, f := range then {
				f(m)
			}
		}
	}
	schema := func(yaml string) func(map[string]string) {
		return func(m map[string]string) {
			m["role/role.yaml"] += "    " + strings.ReplaceAll(yaml, "\n", "\n    ") + "\n"
		}
	}
	errEntry := func(file, entry string) func(map[string]string) {
		return func(m map[string]string) {
			if file == "errors.yaml" {
				m[file] = strings.Replace(m[file], "    ApiErrorData:", "        - "+entry+"\n    ApiErrorData:", 1)
				return
			}
			m[file] = strings.Replace(m[file], "paths:", "x-api-errors:\n  - "+entry+"\npaths:", 1)
		}
	}
	cases := []struct {
		name   string
		mutate func(map[string]string)
		want   string
	}{
		{"path format", rep("role/role.yaml", "/role/get-by-uuid.v1", "/role/getByUuid.v1"), "path must be /<system>/<function-name>.v<N>"},
		{"path system", rep("role/role.yaml", "/role/get-by-uuid.v1", "/other/get-by-uuid.v1"), "must start with the system folder name"},
		{"operationId", rep("role/role.yaml", "operationId: getByUuidV1", "operationId: getByUuid"), "operationId must be getByUuidV1"},
		{"x-role", rep("role/role.yaml", "x-role: private", "x-role: admin"), "x-role is required"},
		{"description", rep("role/role.yaml", "description: Returns a role entity by its uuid.", "summary: x"), "description is required"},
		{"method", rep("role/role.yaml", "    post:", "    put:"), "operation put is not allowed"},
		{"get with params", rep("role/role.yaml", "    post:", "    get:"), "get operations take no params"},
		{"query parameter", rep("role/role.yaml", "      x-role: private\n      requestBody", "      x-role: private\n      parameters:\n        - { name: x, in: query, schema: { type: string } }\n      requestBody"), "only header parameters are allowed"},
		{"params name", rep("role/role.yaml", "schema: { $ref: '#/components/schemas/GetByUuidV1Params' }", "schema: { $ref: '#/components/schemas/GetByUuidV1Result' }"), "schema must be named GetByUuidV1Params"},
		{"response set", rep("role/role.yaml", "        5XX:\n          description: Server error\n          content:\n            application/json:\n              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }\ncomponents", "components"), "responses must be 200 + 4XX + 5XX"},
		{"only 200", rep("role/role.yaml", "        4XX:\n          description: Client error\n          content:\n            application/json:\n              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }\n        5XX:\n          description: Server error\n          content:\n            application/json:\n              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }\ncomponents", "components"), "x-lint-allow-only-200-response"},
		{"error refs", rep("role/role.yaml", "schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }\n        5XX", "schema: { $ref: '../errors.yaml#/components/schemas/ApiErrorData' }\n        5XX"), "4XX and 5XX must reference ApiError"},
		{"oneOf", prop("x: { oneOf: [{ type: string }] }"), "oneOf is not allowed"},
		{"nullable", prop("x: { type: string, nullable: true }"), "nullable is not allowed"},
		{"unsupported keyword", prop("x: { type: string, default: a }"), "keyword default is not supported"},
		{"inline object", prop("x: { type: object, properties: { a: { type: string } } }"), "inline nested objects are not allowed"},
		{"ref sibling", prop("x: { $ref: '#/components/schemas/GetByUuidV1Result', description: x }"), "must not have a sibling description"},
		{"ref sibling in items", prop("x: { type: array, items: { $ref: '#/components/schemas/GetByUuidV1Result', description: x } }"), "must not have a sibling description"},
		{"email format", prop("mail: { type: string, format: email }"), "format email is not allowed"},
		{"unknown format", prop("x: { type: string, format: foo }"), `format "foo" is not allowed`},
		{"bool format", prop("x: { type: boolean, format: int32 }"), "booleans take no format"},
		{"no type", prop("x: { description: x }"), "exactly one type is required"},
		{"items", prop("x: { type: array }"), "arrays need items"},
		{"min max items", prop("x: { type: array, minItems: 3, maxItems: 1, items: { type: string } }"), "minItems must be <= maxItems"},
		{"camelCase key", prop("Foo: { type: string }"), "property keys must be camelCase"},
		{"uuid naming", prop("id: { type: string, format: uuid }"), "format uuid requires the name"},
		{"uuid type", prop("ownerUuid: { type: string }"), "ownerUuid must be string/uuid"},
		{"uuids", prop("ownerUuids: { type: array, items: { type: string, format: uuid } }"), "ending with uuids"},
		{"timestamp", prop("createdTimestamp: { type: integer, format: int64 }"), "containing timestamp"},
		{"ts", prop("createdTs: { type: integer, format: int32 }"), "createdTs must be integer/int64"},
		{"time", prop("startTime: { type: string }"), "startTime must be string/time"},
		{"datetime", prop("startDatetime: { type: string, format: date }"), "startDatetime must be string/date-time"},
		{"password", prop("accessToken: { type: string }"), "accessToken must be string/password"},
		{"required unknown", schema("Extra:\n  type: object\n  required: [b]\n  properties:\n    a: { type: string }"), "b is not a property"},
		{"enum style", schema("State:\n  type: string\n  enum: [ACTIVE, inactive]"), "does not use the case style"},
		{"enum type", schema("State:\n  type: integer\n  enum: [1, 2]"), "only string enums are supported"},
		{"pascal name", schema("extra:\n  type: object\n  properties:\n    a: { type: string }"), "schema name must be PascalCase"},
		{"object type", schema("Extra:\n  type: string"), "needs exactly type: object"},
		{"empty object", schema("Extra:\n  type: object"), "an object needs properties"},
		{"bare array", schema("Extra:\n  type: array\n  items: { type: string }"), "needs exactly type: object"},
		{"system type clash", schema("Role:\n  type: object\n  properties:\n    a: { type: string }"), "clashes with"},
		{"duplicate name", func(m map[string]string) {
			m["access-commons.yaml"] = "openapi: 3.0.3\ninfo: { title: c, version: 1.0.0 }\ncomponents:\n  schemas:\n    GetByUuidV1Result:\n      type: object\n      properties:\n        a: { type: string }\n"
		}, "named like a method's params or result"},
		{"duplicate across files", func(m map[string]string) {
			m["access-commons.yaml"] = "openapi: 3.0.3\ninfo: { title: c, version: 1.0.0 }\ncomponents:\n  schemas:\n    Extra:\n      type: object\n      properties:\n        a: { type: string }\n"
			m["role/role.yaml"] += extraSchemas + "        a: { type: string }\n"
		}, "schema name Extra is already defined"},
		{"common suffix", func(m map[string]string) {
			m["access-common.yaml"] = "openapi: 3.0.3\ninfo: { title: c, version: 1.0.0 }\n"
		}, "the suffix -common.yaml is not allowed"},
		{"shared paths", func(m map[string]string) {
			m["access-commons.yaml"] = "openapi: 3.0.3\ninfo: { title: c, version: 1.0.0 }\npaths: {}\n"
		}, "shared files contain models only"},
		{"shared components", func(m map[string]string) {
			m["access-commons.yaml"] = "openapi: 3.0.3\ninfo: { title: c, version: 1.0.0 }\ncomponents:\n  parameters: {}\n"
		}, "only components.schemas is supported"},
		{"system file paths", func(m map[string]string) {
			m["role/role-commons.yaml"] = "openapi: 3.0.3\ninfo: { title: c, version: 1.0.0 }\npaths:\n  /role/x.v1: {}\n"
		}, "paths are only allowed in a system's main file"},
		{"missing main file", func(m map[string]string) { m["group/group.http.yaml"] = httpYaml("group", "3.0.3") }, "needs a main file group.yaml"},
		{"missing errors.yaml", func(m map[string]string) {
			delete(m, "errors.yaml")
			m["role/role.yaml"] = "openapi: 3.0.3\ninfo: { title: r, version: 1.0.0 }\n"
			delete(m, "role/role.http.yaml")
		}, "every service needs an errors.yaml"},
		{"info.version", rep("role/role.yaml", "  version: 1.0.0\n", ""), "info.version is required"},
		{"reserved code", errEntry("role/role.yaml", "{ code: -32100, name: Custom, message: Custom }"), "is reserved for JSON-RPC and jonson"},
		{"predefined in system", errEntry("role/role.yaml", "{ code: -32700, name: Parse, message: Parse error, httpStatus: 400 }"), "belongs into errors.yaml"},
		{"missing predefined", rep("errors.yaml", "        - { code: -32700, name: Parse, message: \"Parse error\", httpStatus: 400 }\n", ""), "the predefined jonson error Parse (-32700) is missing"},
		{"predefined value", rep("errors.yaml", "message: \"Parse error\"", "message: \"Parse failure\""), "the predefined error must be"},
		{"application status", errEntry("errors.yaml", "{ code: 20001, name: RoleNotFound, message: Role not found, httpStatus: 404 }"), "jonson serves application errors with 500"},
		{"duplicate code", func(m map[string]string) {
			errEntry("errors.yaml", "{ code: 20001, name: RoleNotFound, message: Role not found }")(m)
			errEntry("role/role.yaml", "{ code: 20001, name: RoleMissing, message: Role missing }")(m)
		}, "error code 20001 is already used"},
		{"error name", errEntry("role/role.yaml", "{ code: 1, name: roleMissing, message: x }"), "name must be PascalCase"},
		{"x-api-errors elsewhere", func(m map[string]string) {
			m["role/role-commons.yaml"] = "openapi: 3.0.3\ninfo: { title: c, version: 1.0.0 }\nx-api-errors: []\n"
		}, "x-api-errors are only allowed"},
		{"deprecation", rep("role/role.yaml", "      x-role: private\n      requestBody", "      x-role: private\n      deprecated: true\n      requestBody"), "x-replaced-by"},
		{"deprecation message", rep("role/role.yaml", "      x-role: private\n      requestBody", "      x-role: private\n      deprecated: true\n      x-replaced-by: /role/get-by-uuid.v2\n      x-deprecation-message: old\n      requestBody"), "x-deprecation-message"},
		{"example", rep("role/role.yaml", "            schema: { $ref: '#/components/schemas/GetByUuidV1Params' }", "            schema: { $ref: '#/components/schemas/GetByUuidV1Params' }\n            example: { uuid: nope, other: 1 }"), "example does not match its schema"},
		{"nil uuid example", rep("role/role.yaml", "            schema: { $ref: '#/components/schemas/GetByUuidV1Params' }", "            schema: { $ref: '#/components/schemas/GetByUuidV1Params' }\n            example: { uuid: '00000000-0000-0000-0000-000000000000' }"), "uuid: is required"},
		{"empty string example", func(m map[string]string) {
			m["role/role.yaml"] += "    Extra:\n      type: object\n      required: [x]\n      example: { x: '' }\n      properties:\n        x: { type: string }\n"
		}, "x: is required"},
		{"ref not found", prop("x: { $ref: '#/components/schemas/Missing' }"), "schema Missing not found"},
		{"ref invisible", func(m map[string]string) {
			m["group/group.yaml"] = strings.Replace(systemYaml("group", "3.0.3"), "schema: { $ref: '#/components/schemas/GetByUuidV1Result' }", "schema: { $ref: '../role/role.yaml#/components/schemas/GetByUuidV1Result' }", 1)
		}, "are not visible from this file"},
		{"http prefix", rep("role/role.http.yaml", "/role/files/{fileUuid}", "/files/{fileUuid}"), "raw HTTP paths must start with /role/"},
		{"http param missing", rep("role/role.http.yaml", "      parameters:\n        - { name: fileUuid, in: path, required: true, schema: { type: string, format: uuid } }\n", ""), "needs an in: path parameter"},
		{"http param required", rep("role/role.http.yaml", "in: path, required: true", "in: path"), "path parameters need required: true"},
		{"http param schema", rep("role/role.http.yaml", "schema: { type: string, format: uuid }", "schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }"), "parameter schemas must be inline primitives"},
		{"http overlap", rep("role/role.http.yaml", "paths:\n", "paths:\n  /role/files/latest:\n    get:\n      description: Latest.\n      operationId: latestV1\n      x-role: public\n      responses:\n        '200': { description: OK }\n        4XX: { description: x, content: { application/json: { schema: { $ref: '../errors.yaml#/components/schemas/ApiError' } } } }\n        5XX: { description: x, content: { application/json: { schema: { $ref: '../errors.yaml#/components/schemas/ApiError' } } } }\n"), "both could match the same URL"},
		{"http response", rep("role/role.http.yaml", "        '200':", "        '302':"), "raw HTTP responses must be 2XX"},
		{"http operationId", rep("role/role.http.yaml", "operationId: downloadFileV1", "operationId: download"), "operationId must be <fn>V<N>"},
		{"http two operations", rep("role/role.http.yaml", "    get:", "    post:\n      description: x\n    get:"), "a path needs exactly one operation"},
		{"system folder name", func(m map[string]string) { m["Bad_Name/Bad_Name.yaml"] = systemYaml("Bad_Name", "3.0.3") }, "system folder name"},
		{"openapi version", rep("errors.yaml", "openapi: 3.0.3", "openapi: 2.0"), "openapi must be 3.0.x, 3.1.x or 3.2.x"},
		{"openapi future version", ver("3.3.0"), "openapi must be 3.0.x, 3.1.x or 3.2.x"},
		{"openapi mixed versions", rep("role/role.yaml", "openapi: 3.0.3", "openapi: 3.1.1"), "same OpenAPI minor version"},
		{"type list", prop("x: { type: [string, 'null'] }"), "type lists and null are not supported"},
		{"http operationId clashes with rpc", rep("role/role.http.yaml", "operationId: downloadFileV1", "operationId: getByUuidV1"), "operationId getByUuidV1 clashes with the RPC method /role/get-by-uuid.v1"},
		{"int32 bound", prop("x: { type: integer, format: int32, maximum: 3000000000 }"), "maximum must fit into integer/int32"},
		{"int64 bound", prop("x: { type: integer, format: int64, minimum: -9223372036854775807 }"), "minimum must be between -9007199254740991 and 9007199254740991"},
		{"3.1 int32 exclusive bound", ver("3.1.1", prop("x: { type: integer, format: int32, exclusiveMaximum: 3000000000 }")), "exclusiveMaximum must fit into integer/int32"},
		{"time example without offset", prop("x: { type: string, format: time, example: '12:30:00' }"), "must be a valid time"},
		{"yml file", func(m map[string]string) { m["role/role-commons.yml"] = "openapi: 3.0.3\n" }, "contract files use the extension .yaml"},
		{"model references ApiError", prop("lastError: { $ref: '../errors.yaml#/components/schemas/ApiError' }"), "Extra references ApiError, which leads to an error schema"},
		{"model references ApiErrorData", prop("errorData: { $ref: '../errors.yaml#/components/schemas/ApiErrorData' }"), "Extra references ApiErrorData, which leads to an error schema"},
		{"http body is ApiError", rep("role/role.http.yaml", "      responses:", "      requestBody:\n        content:\n          application/json:\n            schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }\n      responses:"), "the request body references ApiError"},
		{"params property Params", rep("role/role.yaml", "        uuid: { type: string, format: uuid }\n    GetByUuidV1Result:", "        uuid: { type: string, format: uuid }\n        params: { type: string }\n    GetByUuidV1Result:"), "property params maps to the Go field Params, which is reserved"},
		{"property JonsonValidate", prop("jonsonValidate: { type: string }"), "property jonsonValidate maps to the Go field JonsonValidate, which is reserved"},
		{"http parameter JonsonValidate", rep("role/role.http.yaml", "        - { name: fileUuid,", "        - { name: jonsonValidate, in: query, schema: { type: string } }\n        - { name: fileUuid,"), "parameter jonsonValidate maps to the Go name JonsonValidate, which is reserved"},
		{"uuid enum", prop("ownerUuid: { type: string, format: uuid, enum: [00000000-0000-4000-8000-000000000001] }"), "enum is not supported on format uuid"},
		{"uuid pattern", prop("ownerUuid: { type: string, format: uuid, pattern: '^0' }"), "pattern is not supported on format uuid"},
		{"3.0 examples", prop("x: { type: string, examples: [a] }"), "examples needs OpenAPI 3.1 or later; in 3.0 use example"},
		{"3.0 contentEncoding", prop("x: { type: string, contentEncoding: base64 }"), "contentEncoding needs OpenAPI 3.1 or later; in 3.0 use format: byte"},
		{"3.0 exclusiveMinimum number", prop("x: { type: integer, exclusiveMinimum: 0 }"), "in OpenAPI 3.0, exclusiveMinimum must be a boolean"},
		{"3.1 example", ver("3.1.1", prop("x: { type: string, example: a }")), "example is deprecated in OpenAPI 3.1; use examples"},
		{"3.1 format byte", ver("3.1.1", prop("x: { type: string, format: byte }")), "format byte is not part of OpenAPI 3.1; use contentEncoding: base64"},
		{"3.1 exclusiveMinimum boolean", ver("3.1.1", prop("x: { type: integer, minimum: 0, exclusiveMinimum: true }")), "exclusiveMinimum is the bound itself"},
		{"3.1 minimum and exclusiveMinimum", ver("3.1.1", prop("x: { type: integer, minimum: 0, exclusiveMinimum: 1 }")), "use either minimum or exclusiveMinimum, not both"},
		{"3.1 contentEncoding", ver("3.1.1", prop("x: { type: string, contentEncoding: base32 }")), "contentEncoding must be base64"},
		{"3.1 contentEncoding on integer", ver("3.1.1", prop("x: { type: integer, contentEncoding: base64 }")), "contentEncoding is only supported on strings"},
		{"3.1 examples", ver("3.1.1", prop("x: { type: integer, examples: [1, a] }")), "examples/1: example does not match its schema"},
		{"3.1 examples list", ver("3.1.1", prop("x: { type: integer, examples: { a: 1 } }")), "examples of a schema must be a list"},
		{"3.1 const", ver("3.1.1", prop("x: { type: string, const: a }")), "keyword const is not supported"},
		{"3.1 defs", ver("3.1.1", schema("Defs:\n  type: object\n  properties: { a: { type: string } }\n  $defs: {}")), "keyword $defs is not supported"},
		{"3.1 webhooks", ver("3.1.1", func(m map[string]string) { m["role/role.yaml"] += "webhooks: {}\n" }), "webhooks is not supported"},
		{"3.2 query", ver("3.2.0", rep("role/role.yaml", "    post:", "    query:")), "query is not supported in a path item"},
		{"malformed 200", rep("role/role.yaml", "        '200':\n          description: OK\n          content:\n            application/json:\n              schema: { $ref: '#/components/schemas/GetByUuidV1Result' }\n", "        '200': OK\n"), "responses/200: response must be a mapping"},
		{"http requestBody mapping", rep("role/role.http.yaml", "      responses:", "      requestBody: foo\n      responses:"), "requestBody must be a mapping"},
		{"enum format", schema("State:\n  type: string\n  format: uuid\n  enum: [notAUuid]"), "format is not supported on a component schema"},
		{"object constraint", schema("Extra:\n  type: object\n  minLength: 3\n  properties:\n    a: { type: string }"), "minLength is not supported on a component schema"},
		{"int32 example", prop("x: { type: integer, format: int32, example: 3000000000 }"), "must fit into integer/int32"},
		{"float example", prop("x: { type: number, format: float, example: 1.0e+39 }"), "must fit into number/float"},
		{"base64 example", prop("x: { type: string, format: byte, example: '!!' }"), "must be valid base64"},
		{"duplicate predefined", errEntry("errors.yaml", `{ code: -32700, name: Parse, message: "Parse error", httpStatus: 400 }`), "error code -32700 is already used"},
		{"replaced by same version", rep("role/role.yaml", "      x-role: private\n      requestBody", "      x-role: private\n      deprecated: true\n      x-replaced-by: /role/get-by-uuid.v1\n      x-deprecation-message: supported until 2027-01-01\n      requestBody"), "x-replaced-by /role/get-by-uuid.v1 must be a later version than v1"},
		{"replaced by no method", rep("role/role.yaml", "      x-role: private\n      requestBody", "      x-role: private\n      deprecated: true\n      x-replaced-by: somewhere else\n      x-deprecation-message: supported until 2027-01-01\n      requestBody"), "x-replaced-by must be a method /<system>/<fn>.v<N>"},
		{"http replaced by", rep("role/role.http.yaml", "      x-role: private", "      x-role: private\n      deprecated: true\n      x-replaced-by: /role/download-file.v1\n      x-deprecation-message: supported until 2027-01-01"), "x-replaced-by /role/download-file.v1 must be a later version than v1"},
		{"schemas mapping", func(m map[string]string) {
			m["role/role-commons.yaml"] = "openapi: 3.0.3\ninfo: { title: c, version: 1.0.0 }\ncomponents:\n  schemas: []\n"
		}, "components.schemas must be a mapping"},
		{"ts without format", prop("createdTs: { type: integer }"), "createdTs must be integer/int64"},
		{"enum style repeated", schema("State:\n  type: string\n  enum: [fooBar, baz_qux, qux_quux]"), `"qux_quux" does not use the case style`},
		{"3.2 streaming", ver("3.2.0", rep("role/role.yaml", "            schema: { $ref: '#/components/schemas/GetByUuidV1Params' }", "            schema: { $ref: '#/components/schemas/GetByUuidV1Params' }\n            itemSchema: { type: string }")), "streaming media types (itemSchema) are not supported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := base()
			tc.mutate(files)
			mod := module(t)
			systems := filepath.Join(mod, "systems")
			for rel, content := range files {
				write(t, filepath.Join(systems, rel), content)
			}
			out := filepath.Join(mod, "internal")
			code, msg := gen(t, "generate", "-systems", systems, "-out", out)
			if code != 1 || !strings.Contains(msg, tc.want) {
				t.Fatalf("want exit 1 with %q, got %d:\n%s", tc.want, code, msg)
			}
			if _, err := os.Stat(out); err == nil {
				t.Fatal("files were written despite violations")
			}
		})
	}

	valid := []struct {
		name   string
		mutate func(map[string]string)
	}{
		{"response set in any order", ver("3.0.3",
			rep("role/role.yaml", "        '200':\n          description: OK\n          content:\n            application/json:\n              schema: { $ref: '#/components/schemas/GetByUuidV1Result' }\n", ""),
			rep("role/role.yaml", "              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }\ncomponents:", "              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }\n        '200':\n          description: OK\n          content:\n            application/json:\n              schema: { $ref: '#/components/schemas/GetByUuidV1Result' }\ncomponents:"))},
		{"RoleHttp without raw handlers", func(m map[string]string) {
			delete(m, "role/role.http.yaml")
			schema("RoleHttp:\n  type: object\n  properties:\n    a: { type: string }")(m)
		}},
		{"HttpParams name without parameters", ver("3.0.3",
			rep("role/role.http.yaml", "paths:\n", "paths:\n  /role/status:\n    get:\n      description: Status.\n      operationId: statusV1\n      x-role: public\n      responses:\n        '200': { description: OK }\n        4XX: { description: x, content: { application/json: { schema: { $ref: '../errors.yaml#/components/schemas/ApiError' } } } }\n        5XX: { description: x, content: { application/json: { schema: { $ref: '../errors.yaml#/components/schemas/ApiError' } } } }\n"),
			schema("StatusV1HttpParams:\n  type: object\n  properties:\n    a: { type: string }"))},
		{"replaced by a skipped version", rep("role/role.yaml", "      x-role: private\n      requestBody", "      x-role: private\n      deprecated: true\n      x-replaced-by: /role/get-by-uuid.v3\n      x-deprecation-message: supported until 2027-01-01\n      requestBody")},
		{"replaced by another method", rep("role/role.yaml", "      x-role: private\n      requestBody", "      x-role: private\n      deprecated: true\n      x-replaced-by: /group/find.v1\n      x-deprecation-message: supported until 2027-01-01\n      requestBody")},
		{"http replaced by successor", rep("role/role.http.yaml", "      x-role: private", "      x-role: private\n      deprecated: true\n      x-replaced-by: /role/download-file.v2\n      x-deprecation-message: supported until 2027-01-01")},
	}
	for _, tc := range valid {
		t.Run("valid: "+tc.name, func(t *testing.T) {
			files := base()
			tc.mutate(files)
			mod := module(t)
			for rel, content := range files {
				write(t, filepath.Join(mod, "systems", rel), content)
			}
			if code, msg := gen(t, "generate", "-systems", filepath.Join(mod, "systems"), "-out", filepath.Join(mod, "internal")); code != 0 {
				t.Fatalf("want success, got %d:\n%s", code, msg)
			}
		})
	}

	for _, v := range []string{"3.0.3", "3.1.1", "3.2.0"} {
		t.Run("base is valid in "+v, func(t *testing.T) {
			files := base()
			ver(v)(files)
			mod := module(t)
			for rel, content := range files {
				write(t, filepath.Join(mod, "systems", rel), content)
			}
			if code, msg := gen(t, "generate", "-systems", filepath.Join(mod, "systems"), "-out", filepath.Join(mod, "internal")); code != 0 {
				t.Fatalf("base contract fails: %s", msg)
			}
		})
	}

	t.Run("all violations are reported", func(t *testing.T) {
		files := base()
		prop("Foo: { type: string, nullable: true }")(files)
		rep("role/role.yaml", "x-role: private", "x-role: admin")(files)
		mod := module(t)
		for rel, content := range files {
			write(t, filepath.Join(mod, "systems", rel), content)
		}
		_, msg := gen(t, "generate", "-systems", filepath.Join(mod, "systems"), "-out", filepath.Join(mod, "internal"))
		for _, want := range []string{"camelCase", "nullable", "x-role", "3 convention error(s)"} {
			if !strings.Contains(msg, want) {
				t.Errorf("missing %q in:\n%s", want, msg)
			}
		}
	})
}

func TestCustomValidateMustApplyContract(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		ok   bool
		sig  string // the parameters and results, "(v *jonson.Validator)" if empty
	}{
		"extra parameter":      {"p.jonsonOpenapiValidate(v)", false, "(v *jonson.Validator, extra ...bool)"},
		"result":               {"p.jonsonOpenapiValidate(v)\n\treturn nil", false, "(v *jonson.Validator) error"},
		"two validators":       {"p.jonsonOpenapiValidate(v)", false, "(v, w *jonson.Validator)"},
		"applies the contract": {"p.jonsonOpenapiValidate(v)\n\tv.Path(\"uuid\").Skip()", true, ""},
		"no call":              {"v.Path(\"uuid\").Skip()", false, ""},
		"behind a branch":      {"if false {\n\t\tp.jonsonOpenapiValidate(v)\n\t}", false, ""},
		"on another value":     {"(&GetByUuidV1Params{}).jonsonOpenapiValidate(v)", false, ""},
		"in a closure":         {"_ = func() { p.jonsonOpenapiValidate(v) }", false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			mod := module(t)
			systems := filepath.Join(mod, "systems")
			write(t, filepath.Join(systems, "errors.yaml"), errorsYaml("3.1.1"))
			write(t, filepath.Join(systems, "role", "role.yaml"), systemYaml("role", "3.1.1"))
			out := filepath.Join(mod, "internal")
			sig := tc.sig
			if sig == "" {
				sig = "(v *jonson.Validator)"
			}
			write(t, filepath.Join(out, "systems", "role", "validate.go"),
				"package role\n\nimport \"github.com/doejon/jonson\"\n\nfunc (p *GetByUuidV1Params) JonsonValidate"+sig+" {\n\t"+tc.body+"\n}\n")
			code, msg := gen(t, "generate", "-systems", systems, "-out", out)
			if tc.ok {
				if code != 0 {
					t.Fatalf("want success, got %d:\n%s", code, msg)
				}
				return
			}
			if code != 1 || !strings.Contains(msg, "GetByUuidV1Params.JonsonValidate: a handwritten JonsonValidate must ") {
				t.Fatalf("want a convention error, got %d:\n%s", code, msg)
			}
			if _, err := os.Stat(filepath.Join(out, "systems", "role", genFile)); err == nil {
				t.Fatal("files were written despite the violation")
			}
		})
	}
}

func TestModulePath(t *testing.T) {
	for in, want := range map[string]string{
		"module example.com/svc\n":                  "example.com/svc",
		"module example.com/svc // service\n":       "example.com/svc",
		"// x\nmodule \"example.com/svc\"\ngo 1.27": "example.com/svc",
		"modules x\n": "",
	} {
		if got := modulePath([]byte(in)); got != want {
			t.Errorf("modulePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestStubsReceiverNames scaffolds systems whose initial is a fixed parameter name (p for params, w for the
// response writer): their stubs must still compile
func TestStubsReceiverNames(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the go tool")
	}
	mod := module(t)
	systems := filepath.Join(mod, "api", "systems")
	for _, sys := range []string{"payment", "wallet"} {
		if code, msg := gen(t, "scaffold", "-systems", systems, "-system", sys, "-http"); code != 0 {
			t.Fatalf("scaffold %s: %s", sys, msg)
		}
	}
	if code, msg := gen(t, "generate", "-systems", systems, "-out", filepath.Join(mod, "internal"), "-stubs"); code != 0 {
		t.Fatalf("generate: %s", msg)
	}
	if msg, err := goCmd(t, mod, "vet", "./..."); err != nil {
		t.Fatalf("stubs do not compile: %s", msg)
	}
}

func TestInside(t *testing.T) {
	c := &contract{systemsDir: filepath.FromSlash("/svc/systems")}
	for p, want := range map[string]bool{
		"/svc/systems/errors.yaml":      true,
		"/svc/systems/..shared.yaml":    true,
		"/svc/systems/role/role.yaml":   true,
		"/svc/common.yaml":              false,
		"/svc/systems/../common.yaml":   false,
		"/other/systems/role/role.yaml": false,
	} {
		if got := c.inside(filepath.FromSlash(p)); got != want {
			t.Errorf("inside(%s) = %v, want %v", p, got, want)
		}
	}
}

// TestScaffoldKeepsServiceVersion makes sure a new system takes the OpenAPI version of the service's errors.yaml
func TestScaffoldKeepsServiceVersion(t *testing.T) {
	systems := t.TempDir()
	if code, msg := gen(t, "scaffold", "-systems", systems, "-openapi", "3.0.3"); code != 0 {
		t.Fatal(msg)
	}
	if code, msg := gen(t, "scaffold", "-systems", systems, "-system", "invoice", "-http"); code != 0 {
		t.Fatal(msg)
	}
	for _, f := range []string{"invoice/invoice.yaml", "invoice/invoice.http.yaml"} {
		b, err := os.ReadFile(filepath.Join(systems, f))
		if err != nil || !strings.HasPrefix(string(b), "openapi: 3.0.3\n") {
			t.Errorf("%s: %v %.20q", f, err, b)
		}
	}
}
