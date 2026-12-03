package main

import (
	"encoding/base64"
	"fmt"
	"math"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// check loads and checks the contract of one service
func check(systemsDir string) *contract {
	c := load(systemsDir)
	c.checkVersions()
	c.indexSchemas()
	c.parseSchemas()
	c.checkTopLevel()
	c.parseSystems()
	c.parseErrors()
	c.excludeErrorSchemas()
	c.checkIdentifiers()
	c.checkExamples()
	return c
}

var allowedTopLevel = map[string]bool{
	"openapi": true, "info": true, "servers": true, "tags": true, "components": true, "paths": true,
	"externalDocs": true, "x-api-errors": true,
}

func (c *contract) checkTopLevel() {
	for _, f := range c.order {
		for _, k := range f.root.keys {
			switch {
			case f.shared() && k == "paths":
				c.d.add(f.disp, "/paths", "shared files contain models only: paths are not allowed")
			case k == "x-api-errors" && f.kind != fkMain:
				c.d.add(f.disp, "/x-api-errors", "x-api-errors are only allowed at the root of a system's main file and in errors.yaml under ApiError")
			case !allowedTopLevel[k] && !(strings.HasPrefix(k, "x-") && !f.shared()):
				c.d.add(f.disp, ptr("", k), "%s is not supported here", k)
			}
		}
		if info, ok := f.root.obj("info"); !ok || !info.has("version") {
			c.d.add(f.disp, "/info", "info.version is required")
		}
	}
}

var reOpenapi = regexp.MustCompile(`^3\.([012])\.[0-9]+$`)

// checkVersions sets the OpenAPI version of every file. A service uses one minor version in all its files, so a
// $ref never crosses rule sets.
func (c *contract) checkVersions() {
	var first *cfile
	for _, f := range c.order {
		v, _ := f.root.str("openapi")
		m := reOpenapi.FindStringSubmatch(v)
		if m == nil {
			c.d.add(f.disp, "/openapi", "openapi must be 3.0.x, 3.1.x or 3.2.x, got %v", f.root.m["openapi"])
			continue
		}
		f.oas = "3." + m[1]
		if first == nil {
			first = f
		} else if f.oas != first.oas {
			c.d.add(f.disp, "/openapi", "all files of a service must use the same OpenAPI minor version: %s, but %s uses %s", f.oas, first.disp, first.oas)
		}
	}
}

func (c *contract) errorsFile() *cfile {
	return c.files[filepath.Join(c.systemsDir, "errors.yaml")]
}

func (c *contract) parseErrors() {
	codes := map[int]string{}
	names := map[string]string{}
	add := func(f *cfile, p string, e *apiError) {
		if prev, ok := codes[e.code]; ok {
			c.d.add(f.disp, p, "error code %d is already used by %s", e.code, prev)
		}
		if prev, ok := names[e.name]; ok {
			c.d.add(f.disp, p, "error name %s is already used (%s)", e.name, prev)
		}
		codes[e.code] = e.name
		names[e.name] = f.disp
	}

	if ef := c.errorsFile(); ef != nil {
		n := c.schemas[ef.abs]["ApiError"]
		if n == nil {
			c.d.add(ef.disp, "/components/schemas", "errors.yaml must define ApiError")
		} else {
			p := ptr(n.ptr, "x-api-errors")
			found := map[string]bool{}
			for _, e := range c.parseErrorList(ef, p, n.node.m["x-api-errors"], true) {
				add(ef, p, e)
				if pre := predefinedByCode(e.code); pre != nil {
					found[pre.name] = true
					continue
				}
				c.errors = append(c.errors, e)
			}
			for _, pre := range predefinedErrors {
				if !found[pre.name] {
					c.d.add(ef.disp, p, "the predefined jonson error %s (%d) is missing", pre.name, pre.err.Code)
				}
			}
		}
	}
	for _, f := range c.order {
		// x-api-errors in schemas other than errors.yaml's ApiError
		for name, n := range c.schemas[f.abs] {
			if n.node.has("x-api-errors") && !(f == c.errorsFile() && name == "ApiError") {
				c.d.add(f.disp, ptr(n.ptr, "x-api-errors"), "x-api-errors are only allowed under ApiError in errors.yaml and at the root of a system's main file")
			}
		}
		if f.kind != fkMain || !f.root.has("x-api-errors") {
			continue
		}
		for _, e := range c.parseErrorList(f, "/x-api-errors", f.root.m["x-api-errors"], false) {
			add(f, "/x-api-errors", e)
			c.systems[f.system].errors = append(c.systems[f.system].errors, e)
		}
	}
	for _, name := range []string{"ApiError", "ApiClientError", "ApiServerError"} {
		for _, f := range c.order {
			if n := c.schemas[f.abs][name]; n != nil {
				c.checkErrorShape(n)
			}
		}
	}
}

func predefinedByCode(code int) *struct {
	name string
	err  *jonsonError
} {
	for _, p := range predefinedErrors {
		if p.err.Code == code {
			return &struct {
				name string
				err  *jonsonError
			}{p.name, p.err}
		}
	}
	return nil
}

func (c *contract) parseErrorList(f *cfile, p string, v any, predefinedAllowed bool) []*apiError {
	list, ok := v.([]any)
	if !ok {
		if v != nil {
			c.d.add(f.disp, p, "x-api-errors must be a list")
		}
		return nil
	}
	var out []*apiError
	for i, e := range list {
		pp := ptr(p, strconv.Itoa(i))
		m, ok := e.(*obj)
		if !ok {
			c.d.add(f.disp, pp, "an error must be a mapping")
			continue
		}
		for _, k := range m.keys {
			if k != "code" && k != "name" && k != "message" && k != "httpStatus" {
				c.d.add(f.disp, ptr(pp, k), "unknown key %s", k)
			}
		}
		code, okCode := m.m["code"].(int)
		name, _ := m.str("name")
		msg, _ := m.str("message")
		if !okCode {
			c.d.add(f.disp, ptr(pp, "code"), "code must be an integer")
			continue
		}
		if !rePascal.MatchString(name) {
			c.d.add(f.disp, ptr(pp, "name"), "name must be PascalCase")
			continue
		}
		if msg == "" {
			c.d.add(f.disp, ptr(pp, "message"), "message must not be empty")
		}
		status, hasStatus := m.get("httpStatus")
		st, okStatus := status.(int)
		if hasStatus && (!okStatus || st < 100 || st > 599) {
			c.d.add(f.disp, ptr(pp, "httpStatus"), "httpStatus must be an integer between 100 and 599")
		}
		if isReservedCode(code) {
			pre := predefinedByCode(code)
			switch {
			case pre == nil:
				c.d.add(f.disp, pp, "code %d is reserved for JSON-RPC and jonson", code)
			case !predefinedAllowed:
				c.d.add(f.disp, pp, "the predefined error %s belongs into errors.yaml", pre.name)
			case pre.name != name || pre.err.Message != msg || !hasStatus || st != httpStatusOf(pre.err):
				c.d.add(f.disp, pp, "the predefined error must be { code: %d, name: %s, message: %q, httpStatus: %d }",
					code, pre.name, pre.err.Message, httpStatusOf(pre.err))
			}
			out = append(out, &apiError{name: name, message: msg, code: code})
			continue
		}
		if hasStatus && okStatus && st != 500 {
			c.d.add(f.disp, ptr(pp, "httpStatus"), "jonson serves application errors with 500; remove httpStatus or set it to 500")
		}
		out = append(out, &apiError{name: name, message: msg, code: code})
	}
	return out
}

func (c *contract) checkErrorShape(n *named) {
	bad := func(msg string) { c.d.add(n.file.disp, n.ptr, "%s: %s", n.name, msg) }
	if n.kind != nkStruct {
		bad("must be an object")
		return
	}
	keys := map[string]*prop{}
	for _, p := range n.props {
		keys[p.key] = p
		if p.key != "code" && p.key != "message" && p.key != "data" {
			bad("may only have the keys code, message and data")
		}
	}
	if p := keys["code"]; p == nil || (p.t.kind != tInt64 && p.t.kind != tInt32) || !p.required {
		bad("code must be a required integer")
	}
	if p := keys["message"]; p == nil || p.t.kind != tString || !p.required {
		bad("message must be a required string")
	}
	if p := keys["data"]; p != nil && p.required {
		bad("data must be optional")
	}
}

// excludeErrorSchemas marks the error schemas and schemas only they reference as not generated
func (c *contract) excludeErrorSchemas() {
	isErr := func(n *named) bool {
		return n.name == "ApiError" || n.name == "ApiClientError" || n.name == "ApiServerError"
	}
	closure := func(roots []*named) map[*named]bool {
		seen := map[*named]bool{}
		var mark func(n *named)
		mark = func(n *named) {
			if n == nil || seen[n] {
				return
			}
			seen[n] = true
			for _, r := range n.refs {
				mark(r)
			}
		}
		for _, r := range roots {
			mark(r)
		}
		return seen
	}
	var errRoots, roots []*named
	for _, list := range c.byPkg {
		for _, n := range list {
			if isErr(n) {
				errRoots = append(errRoots, n)
			}
		}
	}
	errReach := closure(errRoots)
	for _, list := range c.byPkg {
		for _, n := range list {
			if !errReach[n] {
				roots = append(roots, n)
			}
		}
	}
	for _, s := range c.systems {
		for _, op := range s.rpc {
			roots = append(roots, op.params, op.result)
		}
		for _, op := range s.http {
			roots = append(roots, op.body)
		}
	}
	reach := closure(roots)
	for n := range errReach {
		if isErr(n) || !reach[n] {
			n.excluded = true
		}
	}

	// models must not lead to an error schema: those are never generated, they describe the error responses that
	// jonson writes itself (jonson.Error)
	leadsToErr := map[*named]bool{}
	for n := range errReach {
		for m := range closure([]*named{n}) {
			if isErr(m) {
				leadsToErr[n] = true
				break
			}
		}
	}
	bad := func(file, at, what string, target *named) {
		c.d.add(file, at, "%s references %s, which leads to an error schema: error schemas describe error responses and cannot be used in models", what, target.name)
	}
	for _, list := range c.byPkg {
		for _, n := range list {
			if errReach[n] {
				continue
			}
			for _, r := range n.refs {
				if leadsToErr[r] {
					bad(n.file.disp, n.ptr, n.name, r)
					break
				}
			}
		}
	}
	for _, s := range c.systems {
		for _, op := range s.http {
			if op.body != nil && leadsToErr[op.body] {
				for _, f := range c.order {
					if f.kind == fkHttp && f.system == s.name {
						bad(f.disp, ptr(ptr("/paths", op.path), strings.ToLower(op.method), "requestBody"), "the request body", op.body)
					}
				}
			}
		}
	}
}

// checkIdentifiers reports Go identifiers that would clash within a package
func (c *contract) checkIdentifiers() {
	type origin struct{ file, ptr, what string }
	pkgs := map[string]map[string]origin{}
	add := func(pkg, ident string, o origin) {
		m := pkgs[pkg]
		if m == nil {
			m = map[string]origin{}
			pkgs[pkg] = m
		}
		if prev, ok := m[ident]; ok {
			c.d.add(o.file, o.ptr, "the Go identifier %s of %s clashes with %s (%s#%s)", ident, o.what, prev.what, prev.file, prev.ptr)
			return
		}
		m[ident] = o
	}
	for _, name := range c.systemNames {
		s := c.systems[name]
		var main *cfile
		for _, f := range c.order {
			if f.kind == fkMain && f.system == name {
				main = f
			}
		}
		disp := ""
		if main != nil {
			disp = main.disp
		}
		ids := []string{s.typeName, s.typeName + "Contract", "New" + s.typeName}
		if s.hasHttp {
			ids = append(ids, s.typeName+"Http", s.typeName+"HttpContract", "Register"+s.typeName+"Http")
		}
		for _, id := range ids {
			add(name, id, origin{disp, "/", "the system " + name})
		}
		for _, op := range s.http {
			if httpHasParams(op) {
				add(name, op.goName+"HttpParams", origin{disp, ptr("/paths", op.path), "the parameters of " + op.path})
			}
		}
		for _, e := range s.errors {
			add(name, "Err"+e.name, origin{disp, "/x-api-errors", "error " + e.name})
		}
	}
	for _, e := range c.errors {
		if ef := c.errorsFile(); ef != nil {
			add(pkgCommon, "Err"+e.name, origin{ef.disp, "/components/schemas/ApiError/x-api-errors", "error " + e.name})
		}
	}
	// fields that clash with the embedded jonson.Params or with methods jonson relies on
	reserved := func(goName string, params bool) bool {
		return goName == "JonsonValidate" || goName == "JonsonFieldDescriptions" || (params && goName == "Params")
	}
	for _, s := range c.sortedSystems() {
		for _, op := range s.http {
			for _, par := range op.params {
				if reserved(par.goName, false) {
					for _, f := range c.order {
						if f.kind == fkHttp && f.system == s.name {
							c.d.add(f.disp, ptr(ptr("/paths", op.path), strings.ToLower(op.method), "parameters"),
								"parameter %s maps to the Go name %s, which is reserved", par.name, par.goName)
						}
					}
				}
			}
		}
	}
	for _, pkg := range sortedKeys(c.byPkg) {
		for _, n := range c.byPkg[pkg] {
			if n.excluded {
				continue
			}
			for _, p := range n.props {
				if reserved(p.goName, n.isParams) {
					c.d.add(n.file.disp, ptr(n.ptr, "properties", p.key), "property %s maps to the Go field %s, which is reserved", p.key, p.goName)
				}
			}
			add(n.pkg, n.name, origin{n.file.disp, n.ptr, "schema " + n.name})
			if n.kind == nkEnum {
				for _, v := range n.enum {
					add(n.pkg, n.name+goName(v), origin{n.file.disp, n.ptr, "enum value " + v})
				}
			}
		}
	}
}

func (c *contract) checkExamples() {
	for _, ex := range c.examples {
		for _, msg := range validateValue(ex.value, ex.t, "") {
			c.d.add(ex.file.disp, ex.ptr, "example does not match its schema: %s", msg)
		}
	}
}

// rfc3339FullTime is OpenAPI's format time: RFC 3339 full-time, with an offset; fractional seconds are accepted on
// parse without being part of the layout
const rfc3339FullTime = "15:04:05Z07:00"

var reUuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// validateValue validates an example value against a type
func validateValue(v any, t *typ, at string) []string {
	where := func(msg string, args ...any) []string {
		if at == "" {
			return []string{fmt.Sprintf(msg, args...)}
		}
		return []string{at + ": " + fmt.Sprintf(msg, args...)}
	}
	if tv, ok := v.(time.Time); ok {
		v = tv.Format(time.RFC3339)
		if t.format == "date" {
			v = tv.Format(time.DateOnly)
		}
	}
	switch t.kind {
	case tRef:
		return validateNamed(v, t.ref, at)
	case tAny:
		return nil
	case tString, tUuid, tBytes:
		s, ok := v.(string)
		if !ok {
			return where("must be a string")
		}
		var out []string
		if t.minLength != nil && len([]rune(s)) < *t.minLength {
			out = append(out, where("must be at least %d characters", *t.minLength)...)
		}
		if t.maxLength != nil && len([]rune(s)) > *t.maxLength {
			out = append(out, where("must be at most %d characters", *t.maxLength)...)
		}
		if t.pattern != "" && !regexp.MustCompile(t.pattern).MatchString(s) {
			out = append(out, where("must match %s", t.pattern)...)
		}
		if len(t.enum) > 0 && !contains(t.enum, s) {
			out = append(out, where("must be one of %s", strings.Join(t.enum, ", "))...)
		}
		if !formatOk(t.format, s) {
			out = append(out, where("must be a valid %s", t.format)...)
		}
		// encoding/json decodes []byte from standard base64
		if _, err := base64.StdEncoding.DecodeString(s); t.kind == tBytes && err != nil {
			out = append(out, where("must be valid base64")...)
		}
		return out
	case tInt32, tInt64:
		i, ok := v.(int)
		if !ok {
			return where("must be an integer")
		}
		if t.kind == tInt32 && (i < math.MinInt32 || i > math.MaxInt32) {
			return where("must fit into integer/int32")
		}
		return checkRange(float64(i), t, where)
	case tFloat32, tFloat64:
		f, ok := floatPtr(v)
		if !ok {
			return where("must be a number")
		}
		if t.kind == tFloat32 && math.Abs(*f) > math.MaxFloat32 {
			return where("must fit into number/float")
		}
		return checkRange(*f, t, where)
	case tBool:
		if _, ok := v.(bool); !ok {
			return where("must be a boolean")
		}
	case tArray:
		list, ok := v.([]any)
		if !ok {
			return where("must be an array")
		}
		var out []string
		if t.minItems != nil && len(list) < *t.minItems {
			out = append(out, where("needs at least %d items", *t.minItems)...)
		}
		if t.maxItems != nil && len(list) > *t.maxItems {
			out = append(out, where("needs at most %d items", *t.maxItems)...)
		}
		for i, e := range list {
			out = append(out, validateValue(e, t.items, at+"["+strconv.Itoa(i)+"]")...)
		}
		return out
	case tMap:
		m, ok := v.(*obj)
		if !ok {
			return where("must be an object")
		}
		var out []string
		for _, k := range m.keys {
			out = append(out, validateValue(m.m[k], t.value, joinAt(at, k))...)
		}
		return out
	}
	return nil
}

func joinAt(at, k string) string {
	if at == "" {
		return k
	}
	return at + "." + k
}

func validateNamed(v any, n *named, at string) []string {
	switch n.kind {
	case nkEnum:
		s, ok := v.(string)
		if !ok || !contains(n.enum, s) {
			return []string{strings.TrimPrefix(at+": ", ": ") + "must be one of " + strings.Join(n.enum, ", ")}
		}
		return nil
	case nkMap:
		return validateValue(v, &typ{kind: tMap, value: n.mapValue}, at)
	}
	m, ok := v.(*obj)
	if !ok {
		return []string{strings.TrimPrefix(at+": ", ": ") + "must be an object"}
	}
	var out []string
	known := map[string]*prop{}
	for _, p := range n.props {
		known[p.key] = p
		if _, ok := m.get(p.key); !ok && p.required {
			out = append(out, joinAt(at, p.key)+": is required")
		}
	}
	for _, k := range m.keys {
		p, ok := known[k]
		if !ok {
			out = append(out, joinAt(at, k)+": is not declared in "+n.name)
			continue
		}
		if p.required && isZeroValue(m.m[k], p.t) {
			// the generated code cannot tell these from a missing value
			out = append(out, joinAt(at, k)+": is required")
			continue
		}
		out = append(out, validateValue(m.m[k], p.t, joinAt(at, k))...)
	}
	return out
}

func checkRange(f float64, t *typ, where func(string, ...any) []string) []string {
	var out []string
	if t.minimum != nil && (f < *t.minimum || (t.exclMin && f == *t.minimum)) {
		out = append(out, where("is below the minimum %v", *t.minimum)...)
	}
	if t.maximum != nil && (f > *t.maximum || (t.exclMax && f == *t.maximum)) {
		out = append(out, where("is above the maximum %v", *t.maximum)...)
	}
	return out
}

func formatOk(format, s string) bool {
	var err error
	switch format {
	case "uuid":
		return reUuid.MatchString(s)
	case "date":
		_, err = time.Parse(time.DateOnly, s)
	case "date-time":
		_, err = time.Parse(time.RFC3339, s)
	case "time":
		_, err = time.Parse(rfc3339FullTime, s)
	case "ipv4":
		ip := net.ParseIP(s)
		return ip != nil && ip.To4() != nil && !strings.Contains(s, ":")
	case "ipv6":
		ip := net.ParseIP(s)
		return ip != nil && strings.Contains(s, ":")
	case "uri":
		u, e := url.Parse(s)
		return e == nil && u.Scheme != ""
	}
	return err == nil
}

// sortedSystems returns the systems in name order
func (c *contract) sortedSystems() []*system {
	var out []*system
	for _, name := range c.systemNames {
		out = append(out, c.systems[name])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// isZeroValue reports whether v is "" for a required string or the Nil UUID for a required uuid
func isZeroValue(v any, t *typ) bool {
	s, ok := v.(string)
	return ok && (t.kind == tString && s == "" || t.kind == tUuid && s == "00000000-0000-0000-0000-000000000000")
}
