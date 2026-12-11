package main

import (
	"strconv"
	"strings"

	"github.com/doejon/jonson"
)

var httpMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

func (c *contract) parseSystems() {
	for _, name := range c.systemNames {
		typeName, pkgName, _ := systemNames(name)
		c.systems[name] = &system{name: name, typeName: typeName, pkgName: pkgName}
	}
	for _, f := range c.order {
		paths, hasPaths := f.root.obj("paths")
		if !hasPaths {
			if f.root.has("paths") {
				c.d.add(f.disp, "/paths", "paths must be a mapping")
			}
			continue
		}
		switch f.kind {
		case fkMain:
			c.parseRpcPaths(f, paths)
		case fkHttp:
			c.parseHttpPaths(f, paths)
		default:
			if len(paths.keys) > 0 {
				c.d.add(f.disp, "/paths", "paths are only allowed in a system's main file or its .http.yaml")
			}
		}
	}
	for _, s := range c.systems {
		c.checkHttpOverlap(s)
		c.checkHttpRpcClash(s)
	}
}

// checkHttpRpcClash reports raw HTTP handlers whose method name <system>/<fn>.v<N> is also an RPC method of the
// system: the auth client could not tell them apart, and both would be stubbed into <fn>.v<N>.go
func (c *contract) checkHttpRpcClash(s *system) {
	rpc := map[string]bool{}
	for _, op := range s.rpc {
		rpc[strings.TrimPrefix(op.path, "/")] = true
	}
	for _, f := range c.order {
		if f.kind != fkHttp || f.system != s.name {
			continue
		}
		for _, op := range s.http {
			if rpc[op.rpcMethod] {
				c.d.add(f.disp, ptr(ptr("/paths", op.path), strings.ToLower(op.method), "operationId"),
					"operationId %s clashes with the RPC method /%s of the system", firstLower(op.goName), op.rpcMethod)
			}
		}
	}
}

// operation returns the single operation of a path item
func (c *contract) operation(f *cfile, p string, item *obj, allowed []string) (string, *obj) {
	var method string
	var op *obj
	count := 0
	for _, k := range item.keys {
		pk := ptr(p, k)
		switch {
		case k == "summary" || k == "description" || k == "servers" || strings.HasPrefix(k, "x-"):
		case k == "parameters":
			c.d.add(f.disp, pk, "declare parameters on the operation")
		case contains(httpMethods, k):
			count++
			if !contains(allowed, k) {
				c.d.add(f.disp, pk, "operation %s is not allowed, use %s", k, strings.Join(allowed, " or "))
				continue
			}
			o, ok := item.m[k].(*obj)
			if !ok {
				c.d.add(f.disp, pk, "operation must be a mapping")
				continue
			}
			method, op = k, o
		default:
			c.d.add(f.disp, pk, "%s is not supported in a path item", k)
		}
	}
	if count != 1 {
		c.d.add(f.disp, p, "a path needs exactly one operation, got %d", count)
		return "", nil
	}
	return method, op
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

var allowedOpKeys = map[string]bool{
	"description": true, "summary": true, "operationId": true, "parameters": true, "requestBody": true,
	"responses": true, "deprecated": true, "tags": true,
	"x-role": true, "x-replaced-by": true, "x-deprecation-message": true,
	"x-lint-request-content-type": true, "x-lint-allow-only-200-response": true,
}

// common checks of an operation; returns description, role and the deprecation message. fn and version name the
// operation (/<system>/<fn>.v<N>); fn is "" if the operation could not be named.
func (c *contract) opBasics(f *cfile, p string, op *obj, rpc bool, fn string, version int) (string, string, string) {
	for _, k := range op.keys {
		if !allowedOpKeys[k] && !(strings.HasPrefix(k, "x-") && !strings.HasPrefix(k, "x-lint-")) {
			c.d.add(f.disp, ptr(p, k), "%s is not supported in an operation", k)
		}
		if !rpc && (k == "x-lint-request-content-type" || k == "x-lint-allow-only-200-response") {
			c.d.add(f.disp, ptr(p, k), "%s is not supported in a .http.yaml", k)
		}
	}
	desc, _ := op.str("description")
	if strings.TrimSpace(desc) == "" {
		c.d.add(f.disp, ptr(p, "description"), "description is required")
	}
	role, _ := op.str("x-role")
	if role != "private" && role != "public" {
		c.d.add(f.disp, ptr(p, "x-role"), "x-role is required and must be private or public")
	}
	deprecated := ""
	if op.boolean("deprecated") {
		// a replacement of the same function must be a later version; any other method may replace it
		replaced, _ := op.str("x-replaced-by")
		m := reRpcPath.FindStringSubmatch(replaced)
		switch {
		case op.has("x-replaced-by") && m == nil:
			c.d.add(f.disp, ptr(p, "x-replaced-by"), "x-replaced-by must be a method /<system>/<fn>.v<N>")
		case m != nil && fn != "" && m[1] == f.system && m[2] == fn:
			if v, _ := strconv.Atoi(m[3]); v <= version {
				c.d.add(f.disp, ptr(p, "x-replaced-by"), "x-replaced-by %s must be a later version than v%d", replaced, version)
			}
		case !op.has("x-replaced-by") && !strings.Contains(desc, "Replaced by"):
			c.d.add(f.disp, ptr(p, "deprecated"), "a deprecated operation needs x-replaced-by: /<system>/<fn>.v<N> or a description containing \"Replaced by\"")
		}
		msg, _ := op.str("x-deprecation-message")
		if msg == "" || strings.ContainsAny(msg, "\r\n") || !reUntilDate.MatchString(msg) {
			c.d.add(f.disp, ptr(p, "x-deprecation-message"), "a deprecated operation needs a single-line x-deprecation-message with a removal date (\"supported until YYYY-MM-DD\")")
		}
		deprecated = msg
		if deprecated == "" {
			deprecated = "deprecated"
		}
	}
	return desc, role, deprecated
}

func (c *contract) parseRpcPaths(f *cfile, paths *obj) {
	sys := c.systems[f.system]
	for _, path := range paths.keys {
		p := ptr("/paths", path)
		if path == "/health" {
			continue
		}
		item, ok := paths.m[path].(*obj)
		if !ok {
			c.d.add(f.disp, p, "path item must be a mapping")
			continue
		}
		m := reRpcPath.FindStringSubmatch(path)
		if m == nil || !reKebab.MatchString(m[1]) || !reKebab.MatchString(m[2]) || !reVersion.MatchString(m[3]) {
			c.d.add(f.disp, p, "path must be /<system>/<function-name>.v<N> using [a-z0-9-] and N >= 1")
			continue
		}
		if m[1] != f.system {
			c.d.add(f.disp, p, "path must start with the system folder name /%s/", f.system)
			continue
		}
		version, _ := strconv.Atoi(m[3])
		goMethod, ok := methodGoName(m[2], version)
		if !ok {
			c.d.add(f.disp, p, "function name %s cannot be mapped to a Go method and back", m[2])
			continue
		}
		method, op := c.operation(f, p, item, []string{"get", "post"})
		if op == nil {
			continue
		}
		op_ := ptr(p, method)
		desc, role, deprecated := c.opBasics(f, op_, op, true, m[2], version)
		r := &rpcOp{system: f.system, fn: m[2], version: version, goName: goMethod, path: path, method: method,
			role: role, description: desc, deprecated: deprecated}

		if id, _ := op.str("operationId"); id != firstLower(goMethod) {
			c.d.add(f.disp, ptr(op_, "operationId"), "operationId must be %s", firstLower(goMethod))
		}
		c.rpcParameters(f, op_, op)
		r.params = c.rpcRequestBody(f, op_, op, method, goMethod)
		r.result = c.rpcResponses(f, op_, op, goMethod)
		sys.rpc = append(sys.rpc, r)
	}
}

func (c *contract) rpcParameters(f *cfile, p string, op *obj) {
	v, ok := op.get("parameters")
	if !ok {
		return
	}
	list, ok := v.([]any)
	if !ok {
		c.d.add(f.disp, ptr(p, "parameters"), "parameters must be a list")
		return
	}
	for i, e := range list {
		pp := ptr(p, "parameters", strconv.Itoa(i))
		par, ok := e.(*obj)
		if !ok || par.has("$ref") {
			c.d.add(f.disp, pp, "parameters must be inline mappings")
			continue
		}
		if in, _ := par.str("in"); in != "header" {
			c.d.add(f.disp, ptr(pp, "in"), "only header parameters are allowed; inputs go in the JSON body")
		}
	}
}

func (c *contract) singleContent(f *cfile, p string, holder *obj) (string, *obj) {
	content, ok := holder.obj("content")
	if !ok {
		c.d.add(f.disp, ptr(p, "content"), "content is required")
		return "", nil
	}
	if len(content.keys) != 1 {
		c.d.add(f.disp, ptr(p, "content"), "exactly one content type is required")
		return "", nil
	}
	ct := content.keys[0]
	media, ok := content.m[ct].(*obj)
	if !ok {
		media = &obj{m: map[string]any{}}
		if content.m[ct] != nil {
			c.d.add(f.disp, ptr(p, "content", ct), "media type must be a mapping")
		}
	}
	for _, k := range []string{"itemSchema", "itemEncoding", "prefixEncoding"} {
		if media.has(k) {
			c.d.add(f.disp, ptr(p, "content", ct, k), "streaming media types (%s) are not supported", k)
		}
	}
	return ct, media
}

// schemaRef resolves media.schema, which must be a $ref to a schema named want (if want != "")
func (c *contract) mediaRef(f *cfile, p string, media *obj, want string) *named {
	sv, ok := media.obj("schema")
	if !ok {
		c.d.add(f.disp, ptr(p, "schema"), "a JSON body needs a schema $ref")
		return nil
	}
	ref, ok := sv.str("$ref")
	if !ok || len(sv.keys) != 1 {
		c.d.add(f.disp, ptr(p, "schema"), "schema must be a single $ref to a named schema")
		return nil
	}
	n := c.resolveRef(f, ptr(p, "schema", "$ref"), ref)
	if n == nil {
		return nil
	}
	if want != "" && n.name != want {
		c.d.add(f.disp, ptr(p, "schema", "$ref"), "schema must be named %s", want)
		return nil
	}
	if want != "" && n.pkg != f.system {
		c.d.add(f.disp, ptr(p, "schema", "$ref"), "%s must be defined in the system", want)
		return nil
	}
	c.collectMediaExamples(f, p, media, &typ{kind: tRef, ref: n})
	return n
}

func (c *contract) rpcRequestBody(f *cfile, p string, op *obj, method, goMethod string) *named {
	rb, ok := op.obj("requestBody")
	if !ok {
		if op.has("requestBody") {
			c.d.add(f.disp, ptr(p, "requestBody"), "requestBody must be a mapping")
		}
		return nil
	}
	p = ptr(p, "requestBody")
	if method == "get" {
		c.d.add(f.disp, p, "get operations take no params; use post")
		return nil
	}
	want, _ := op.str("x-lint-request-content-type")
	if want == "" {
		want = "application/json"
	}
	ct, media := c.singleContent(f, p, rb)
	if media == nil {
		return nil
	}
	if ct != want {
		c.d.add(f.disp, ptr(p, "content", ct), "the content type must be %s (set x-lint-request-content-type to override)", want)
		return nil
	}
	if ct != "application/json" {
		return nil // raw body, read via jonson.RequireHttpRequest
	}
	n := c.mediaRef(f, ptr(p, "content", ct), media, goMethod+"Params")
	if n != nil {
		if n.kind != nkStruct {
			c.d.add(f.disp, ptr(p, "content", ct, "schema"), "params must be an object with properties")
			return nil
		}
		n.isParams = true
	}
	return n
}

func (c *contract) rpcResponses(f *cfile, p string, op *obj, goMethod string) *named {
	responses, ok := op.obj("responses")
	if !ok {
		c.d.add(f.disp, ptr(p, "responses"), "responses are required")
		return nil
	}
	p = ptr(p, "responses")
	has200, hasErrs := responses.has("200"), responses.has("4XX") && responses.has("5XX")
	switch n := len(responses.keys); {
	case hasErrs && (n == 2 || n == 3 && has200):
	case has200 && n == 1:
		if !op.boolean("x-lint-allow-only-200-response") {
			c.d.add(f.disp, p, "only 200 needs x-lint-allow-only-200-response: true")
		}
	default:
		c.d.add(f.disp, p, "responses must be 200 + 4XX + 5XX, 4XX + 5XX, or only 200, got %s", strings.Join(responses.keys, ", "))
	}
	c.errorResponses(f, p, responses)
	r200, ok := responses.obj("200")
	if !ok {
		if has200 {
			c.d.add(f.disp, ptr(p, "200"), "response must be a mapping")
		}
		return nil
	}
	if !r200.has("content") {
		return nil
	}
	ct, media := c.singleContent(f, ptr(p, "200"), r200)
	if media == nil {
		return nil
	}
	if ct != "application/json" {
		if media.has("schema") {
			c.d.add(f.disp, ptr(p, "200", "content", ct, "schema"), "a non-JSON result takes no schema")
		}
		return nil
	}
	n := c.mediaRef(f, ptr(p, "200", "content", ct), media, goMethod+"Result")
	if n != nil && n.kind != nkStruct {
		c.d.add(f.disp, ptr(p, "200", "content", ct, "schema"), "a result must be an object with properties")
		return nil
	}
	return n
}

// errorResponses checks 4XX and 5XX
func (c *contract) errorResponses(f *cfile, p string, responses *obj) {
	names := map[string]string{}
	for _, code := range []string{"4XX", "5XX"} {
		r, ok := responses.obj(code)
		if !ok {
			if responses.has(code) {
				c.d.add(f.disp, ptr(p, code), "response must be a mapping")
			}
			continue
		}
		ct, media := c.singleContent(f, ptr(p, code), r)
		if media == nil {
			continue
		}
		if ct != "application/json" {
			c.d.add(f.disp, ptr(p, code, "content", ct), "error responses must be application/json")
			continue
		}
		if n := c.mediaRef(f, ptr(p, code, "content", ct), media, ""); n != nil {
			names[code] = n.name
		}
	}
	if len(names) == 2 {
		ok := (names["4XX"] == "ApiError" && names["5XX"] == "ApiError") ||
			(names["4XX"] == "ApiClientError" && names["5XX"] == "ApiServerError")
		if !ok {
			c.d.add(f.disp, p, "4XX and 5XX must reference ApiError, or ApiClientError and ApiServerError")
		}
	}
}

func (c *contract) parseHttpPaths(f *cfile, paths *obj) {
	sys := c.systems[f.system]
	sys.hasHttp = true
	ids := map[string]string{}
	for _, path := range paths.keys {
		p := ptr("/paths", path)
		item, ok := paths.m[path].(*obj)
		if !ok {
			c.d.add(f.disp, p, "path item must be a mapping")
			continue
		}
		segs, ok := c.parseTemplate(f, p, path, f.system)
		if !ok {
			continue
		}
		method, op := c.operation(f, p, item, httpMethods)
		if op == nil {
			continue
		}
		op_ := ptr(p, method)
		h := &httpOp{system: f.system, path: path, segs: segs, method: strings.ToUpper(method)}
		opFn, opVersion := "", 0
		id, _ := op.str("operationId")
		if !reOperation.MatchString(id) {
			c.d.add(f.disp, ptr(op_, "operationId"), "operationId must be <fn>V<N> in camelCase")
		} else {
			fn, version := splitOperationId(id)
			goMethod, ok := methodGoName(fn, version)
			if !ok || firstLower(goMethod) != id {
				c.d.add(f.disp, ptr(op_, "operationId"), "operationId %s cannot be mapped to a Go method and back", id)
			} else {
				h.goName = goMethod
				h.rpcMethod = f.system + "/" + fn + ".v" + strconv.Itoa(version)
				opFn, opVersion = fn, version
				if prev, ok := ids[id]; ok {
					c.d.add(f.disp, ptr(op_, "operationId"), "operationId %s is already used by %s", id, prev)
				}
				ids[id] = path
			}
		}
		h.description, h.role, h.deprecated = c.opBasics(f, op_, op, false, opFn, opVersion)
		h.params = c.httpParameters(f, op_, op, segs)
		h.body, h.bodyNeeded = c.httpRequestBody(f, op_, op)
		for _, par := range h.params {
			if h.body != nil && par.goName == "Body" {
				c.d.add(f.disp, ptr(op_, "parameters"), "parameter %s clashes with the JSON body field Body", par.name)
			}
		}
		c.httpResponses(f, op_, op)
		if h.goName != "" {
			sys.http = append(sys.http, h)
		}
	}
}

func splitOperationId(id string) (string, int) {
	m, v := jonson.SplitGoMethodName(firstUpper(id))
	return m, int(v)
}

func (c *contract) parseTemplate(f *cfile, p, path, sys string) ([]segment, bool) {
	prefix := "/" + sys + "/"
	if !strings.HasPrefix(path, prefix) || len(path) == len(prefix) {
		c.d.add(f.disp, p, "raw HTTP paths must start with %s and have at least one more segment", prefix)
		return nil, false
	}
	var segs []segment
	for _, s := range strings.Split(path[len(prefix):], "/") {
		switch {
		case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") && reCamel.MatchString(s[1:len(s)-1]):
			segs = append(segs, segment{param: s[1 : len(s)-1]})
		case reKebab.MatchString(s) || regexpLiteral.MatchString(s):
			segs = append(segs, segment{literal: s})
		default:
			c.d.add(f.disp, p, "segment %q must be [a-z0-9-] or a whole-segment parameter {camelCase}", s)
			return nil, false
		}
	}
	return segs, true
}

func (c *contract) httpParameters(f *cfile, p string, op *obj, segs []segment) []*httpParam {
	var out []*httpParam
	seen := map[string]bool{}
	goNames := map[string]bool{}
	pathParams := map[string]bool{}
	if v, ok := op.get("parameters"); ok {
		list, ok := v.([]any)
		if !ok {
			c.d.add(f.disp, ptr(p, "parameters"), "parameters must be a list")
			list = nil
		}
		for i, e := range list {
			pp := ptr(p, "parameters", strconv.Itoa(i))
			par, ok := e.(*obj)
			if !ok || par.has("$ref") {
				c.d.add(f.disp, pp, "parameters must be inline mappings")
				continue
			}
			name, _ := par.str("name")
			in, _ := par.str("in")
			if in == "header" {
				continue
			}
			if in != "path" && in != "query" {
				c.d.add(f.disp, ptr(pp, "in"), "in must be path, query or header")
				continue
			}
			if !reCamel.MatchString(name) {
				c.d.add(f.disp, ptr(pp, "name"), "parameter names must be camelCase")
				continue
			}
			if seen[in+name] {
				c.d.add(f.disp, ptr(pp, "name"), "parameter %s is declared twice", name)
				continue
			}
			seen[in+name] = true
			sn, ok := par.obj("schema")
			if !ok {
				c.d.add(f.disp, ptr(pp, "schema"), "a parameter needs an inline schema")
				continue
			}
			owner := &named{file: f, pkg: f.system}
			t := c.parseType(f, ptr(pp, "schema"), sn, "", owner)
			if t == nil {
				continue
			}
			primitive := func(t *typ) bool {
				return t.kind != tArray && t.kind != tMap && t.kind != tRef && t.kind != tAny && t.kind != tBytes
			}
			if !primitive(t) && !(in == "query" && t.kind == tArray && primitive(t.items)) {
				c.d.add(f.disp, ptr(pp, "schema"), "parameter schemas must be inline primitives (query parameters also arrays of primitives)")
				continue
			}
			c.checkNameFormat(f, ptr(pp, "name"), name, t, par.boolean("x-lint-ignore-format") || sn.boolean("x-lint-ignore-format"))
			required := par.boolean("required")
			if in == "path" {
				pathParams[name] = true
				if !required {
					c.d.add(f.disp, ptr(pp, "required"), "path parameters need required: true")
				}
			}
			gn := goName(name)
			if goNames[gn] {
				c.d.add(f.disp, ptr(pp, "name"), "parameter %s maps to an existing Go field %s", name, gn)
				continue
			}
			goNames[gn] = true
			desc, _ := par.str("description")
			hp := &httpParam{name: name, in: in, goName: gn, t: t, required: required, description: desc}
			c.collectMediaExamples(f, pp, par, t)
			out = append(out, hp)
		}
	}
	for _, s := range segs {
		if s.param != "" && !pathParams[s.param] {
			c.d.add(f.disp, ptr(p, "parameters"), "path parameter {%s} needs an in: path parameter", s.param)
		}
		delete(pathParams, s.param)
	}
	for name := range pathParams {
		c.d.add(f.disp, ptr(p, "parameters"), "path parameter %s is not part of the path", name)
	}
	// path parameters in path order first, then query parameters
	var sorted []*httpParam
	for _, s := range segs {
		for _, hp := range out {
			if hp.in == "path" && hp.name == s.param {
				sorted = append(sorted, hp)
			}
		}
	}
	for _, hp := range out {
		if hp.in == "query" {
			sorted = append(sorted, hp)
		}
	}
	return sorted
}

func (c *contract) httpRequestBody(f *cfile, p string, op *obj) (*named, bool) {
	rb, ok := op.obj("requestBody")
	if !ok {
		if op.has("requestBody") {
			c.d.add(f.disp, ptr(p, "requestBody"), "requestBody must be a mapping")
		}
		return nil, false
	}
	p = ptr(p, "requestBody")
	ct, media := c.singleContent(f, p, rb)
	if media == nil || ct != "application/json" {
		return nil, false
	}
	n := c.mediaRef(f, ptr(p, "content", ct), media, "")
	if n != nil && n.kind == nkEnum {
		c.d.add(f.disp, ptr(p, "content", ct, "schema"), "a JSON body must be an object or a map")
		return nil, false
	}
	return n, rb.boolean("required")
}

func (c *contract) httpResponses(f *cfile, p string, op *obj) {
	responses, ok := op.obj("responses")
	if !ok {
		c.d.add(f.disp, ptr(p, "responses"), "responses are required")
		return
	}
	p = ptr(p, "responses")
	for _, k := range responses.keys {
		if k == "4XX" || k == "5XX" || k == "2XX" || (len(k) == 3 && k[0] == '2' && isDigits(k)) {
			continue
		}
		c.d.add(f.disp, ptr(p, k), "raw HTTP responses must be 2XX (or 2xx codes), 4XX and 5XX")
	}
	if !responses.has("4XX") || !responses.has("5XX") {
		c.d.add(f.disp, p, "4XX and 5XX are required")
	}
	c.errorResponses(f, p, responses)
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// checkHttpOverlap reports templates that may match the same URL
func (c *contract) checkHttpOverlap(s *system) {
	for i, a := range s.http {
		for _, b := range s.http[i+1:] {
			if len(a.segs) != len(b.segs) {
				continue
			}
			distinct := false
			for k := range a.segs {
				if a.segs[k].param == "" && b.segs[k].param == "" && a.segs[k].literal != b.segs[k].literal {
					distinct = true
				}
			}
			if !distinct {
				f := c.files[httpFileOf(c, s.name)]
				c.d.add(f.disp, ptr("/paths", b.path), "path overlaps with %s: both could match the same URL", a.path)
			}
		}
	}
}

func httpFileOf(c *contract, sys string) string {
	for _, f := range c.order {
		if f.kind == fkHttp && f.system == sys {
			return f.abs
		}
	}
	return ""
}
