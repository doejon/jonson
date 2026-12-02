package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

const genFile = "jonson.openapi.gen.go"

type genOpts struct {
	out        string // absolute -out
	importBase string // import path of -out
	jonsonPath string
	custom     map[string]map[string]bool // package -> types with a handwritten JonsonValidate
}

// gfile builds one generated Go file
type gfile struct {
	o        *genOpts
	pkg      string // generated package: system folder name, pkgCommon or pkgGlobals
	pkgName  string
	imports  map[string]string // import path -> name
	body     bytes.Buffer
	patterns []string
	helpers  map[string]bool
}

// validateDefault writes the default JonsonValidate of a generated type, which only applies the contract's rules,
// unless the package declares a handwritten JonsonValidate for it
func (g *gfile) validateDefault(recv, typeName string, pointer bool) {
	if g.o.custom[g.pkg][typeName] {
		return
	}
	recvType := typeName
	if pointer {
		recvType = "*" + typeName
	}
	g.p("// JonsonValidate applies the rules of the contract. To add rules, write JonsonValidate in validate.models.go")
	g.p("// of this package and run go generate: this default is then no longer generated, and yours must call")
	g.p("// %s.jonsonOpenapiValidate(v).", recv)
	g.p("func (%s %s) JonsonValidate(v *%s.Validator) {", recv, recvType, g.jonson())
	g.p("%s.jonsonOpenapiValidate(v)", recv)
	g.p("}")
	g.p("")
}

func newGfile(o *genOpts, pkg, pkgName string) *gfile {
	return &gfile{o: o, pkg: pkg, pkgName: pkgName, imports: map[string]string{}, helpers: map[string]bool{}}
}

func (g *gfile) use(path string) string {
	name := path[strings.LastIndex(path, "/")+1:]
	if path == g.o.jonsonPath {
		name = "jonson"
	}
	g.imports[path] = name
	return name
}

func (g *gfile) jonson() string { return g.use(g.o.jonsonPath) }

func (g *gfile) p(format string, args ...any) {
	fmt.Fprintf(&g.body, format, args...)
	g.body.WriteByte('\n')
}

// pkgImport returns the import path of a generated package
func (o *genOpts) pkgImport(pkg string) string {
	switch pkg {
	case pkgCommon:
		return o.importBase + "/models/common"
	case pkgGlobals:
		return o.importBase + "/models/globals"
	}
	return o.importBase + "/systems/" + pkg
}

func (o *genOpts) pkgDir(pkg string) string {
	switch pkg {
	case pkgCommon:
		return filepath.Join(o.out, "models", "common")
	case pkgGlobals:
		return filepath.Join(o.out, "models", "globals")
	}
	return filepath.Join(o.out, "systems", pkg)
}

func (g *gfile) qual(n *named) string {
	if n.pkg == g.pkg {
		return n.name
	}
	return g.use(g.o.pkgImport(n.pkg)) + "." + n.name
}

func (g *gfile) goType(t *typ) string {
	switch t.kind {
	case tString:
		return "string"
	case tUuid:
		return g.use("uuid") + ".UUID"
	case tBytes:
		return "[]byte"
	case tInt32:
		return "int32"
	case tInt64:
		return "int64"
	case tFloat32:
		return "float32"
	case tFloat64:
		return "float64"
	case tBool:
		return "bool"
	case tAny:
		return "any"
	case tArray:
		return "[]" + g.goType(t.items)
	case tMap:
		return "map[string]" + g.goType(t.value)
	case tRef:
		if t.ref.kind == nkStruct {
			return "*" + g.qual(t.ref)
		}
		return g.qual(t.ref)
	}
	panic("unknown type")
}

// nilable reports whether the Go type of t can be nil
func nilable(t *typ) bool {
	switch t.kind {
	case tBytes, tAny, tArray, tMap:
		return true
	case tRef:
		return t.ref.kind != nkEnum
	}
	return false
}

func (g *gfile) fieldType(t *typ, required bool) string {
	if required || nilable(t) {
		return g.goType(t)
	}
	return "*" + g.goType(t)
}

func comment(prefix, text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	var b strings.Builder
	for _, l := range strings.Split(text, "\n") {
		b.WriteString(prefix + "// " + strings.TrimRight(l, " \t") + "\n")
	}
	return b.String()
}

func typeDoc(name, desc string) string {
	if strings.TrimSpace(desc) == "" {
		return ""
	}
	return comment("", name+" "+firstLower1(desc))
}

// firstLower1 lowercases the first word of a description ("Returns x" -> "returns x"),
// so doc comments read "Name returns x"; acronyms ("URL ...") are kept
func firstLower1(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 1 && unicode.IsUpper(r[0]) && unicode.IsLower(r[1]) {
		r[0] = unicode.ToLower(r[0])
	}
	return string(r)
}

// needsValidation reports whether a value of type t needs validation code
func needsValidation(t *typ) bool {
	switch t.kind {
	case tString:
		return len(t.enum) > 0 || t.minLength != nil || t.maxLength != nil || t.pattern != "" || formatChecked(t.format)
	case tInt32, tInt64, tFloat32, tFloat64:
		return t.minimum != nil || t.maximum != nil
	case tArray:
		return t.minItems != nil || t.maxItems != nil || needsValidation(t.items)
	case tMap:
		return needsValidation(t.value)
	case tRef:
		switch t.ref.kind {
		case nkStruct, nkEnum:
			return true
		case nkMap:
			return needsValidation(t.ref.mapValue)
		}
	}
	return false
}

func formatChecked(f string) bool {
	return f == "date" || f == "date-time" || f == "time"
}

// numLit writes a bound; integral values as integers, so they read like the contract and stay exact
func numLit(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) <= maxExactInt {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// emitValue validates x (of type goType(t)) at the validator path args; it always touches the path
func (g *gfile) emitValue(path, x string, t *typ, depth int, nonNil bool) {
	checks := 0
	chk := func(cond, msg string) {
		g.p("v.Path(%s).Check(%s, %s)", path, cond, strconv.Quote(msg))
		checks++
	}
	switch t.kind {
	case tString:
		if len(t.enum) > 0 {
			quoted := make([]string, len(t.enum))
			for i, e := range t.enum {
				quoted[i] = strconv.Quote(e)
			}
			chk(g.use("slices")+".Contains([]string{"+strings.Join(quoted, ", ")+"}, "+x+")", "must be one of: "+strings.Join(t.enum, ", "))
		}
		if t.minLength != nil {
			chk(fmt.Sprintf("%s.RuneCountInString(%s) >= %d", g.use("unicode/utf8"), x, *t.minLength), fmt.Sprintf("must be at least %d characters", *t.minLength))
		}
		if t.maxLength != nil {
			chk(fmt.Sprintf("%s.RuneCountInString(%s) <= %d", g.use("unicode/utf8"), x, *t.maxLength), fmt.Sprintf("must be at most %d characters", *t.maxLength))
		}
		if t.pattern != "" {
			g.use("regexp")
			g.patterns = append(g.patterns, t.pattern)
			chk(fmt.Sprintf("jonsonOpenapiPattern%d.MatchString(%s)", len(g.patterns)-1, x), "must match the pattern "+t.pattern)
		}
		if formatChecked(t.format) {
			g.helpers[t.format] = true
			chk(fmt.Sprintf("%s(%s)", helperName(t.format), x), "must be a valid "+t.format)
		}
	case tInt32, tInt64, tFloat32, tFloat64:
		if t.minimum != nil {
			op, word := ">=", "at least"
			if t.exclMin {
				op, word = ">", "greater than"
			}
			chk(fmt.Sprintf("%s %s %s", x, op, numLit(*t.minimum)), "must be "+word+" "+numLit(*t.minimum))
		}
		if t.maximum != nil {
			op, word := "<=", "at most"
			if t.exclMax {
				op, word = "<", "less than"
			}
			chk(fmt.Sprintf("%s %s %s", x, op, numLit(*t.maximum)), "must be "+word+" "+numLit(*t.maximum))
		}
	case tArray:
		if t.minItems != nil {
			chk(fmt.Sprintf("len(%s) >= %d", x, *t.minItems), fmt.Sprintf("needs at least %d items", *t.minItems))
		}
		if t.maxItems != nil {
			chk(fmt.Sprintf("len(%s) <= %d", x, *t.maxItems), fmt.Sprintf("needs at most %d items", *t.maxItems))
		}
		if checks == 0 {
			g.p("v.Path(%s).Skip()", path)
		}
		if needsValidation(t.items) {
			i, e := fmt.Sprintf("i%d", depth), fmt.Sprintf("e%d", depth)
			g.p("for %s, %s := range %s {", i, e, x)
			g.emitValue(path+", v.Index("+i+")", e, t.items, depth+1, false)
			g.p("}")
		}
		return
	case tMap:
		g.p("v.Path(%s).Skip()", path)
		if needsValidation(t.value) {
			k, e := fmt.Sprintf("k%d", depth), fmt.Sprintf("e%d", depth)
			g.p("for %s, %s := range %s {", k, e, x)
			g.emitValue(path+", "+k, e, t.value, depth+1, false)
			g.p("}")
		}
		return
	case tRef:
		switch t.ref.kind {
		case nkEnum:
			chk(x+".IsValid()", "must be one of: "+strings.Join(t.ref.enum, ", "))
		case nkStruct, nkMap:
			if nonNil {
				g.p("v.Path(%s).Validate(%s)", path, x)
			} else {
				g.p("if %s == nil {", x)
				g.p("v.Path(%s).Message(%q)", path, "must not be null")
				g.p("} else {")
				g.p("v.Path(%s).Validate(%s)", path, x)
				g.p("}")
			}
			return
		}
	}
	if checks == 0 {
		g.p("v.Path(%s).Skip()", path)
	}
}

func helperName(format string) string {
	switch format {
	case "date":
		return "jonsonOpenapiIsDate"
	case "date-time":
		return "jonsonOpenapiIsDateTime"
	}
	return "jonsonOpenapiIsTime"
}

// emitField validates a struct field
func (g *gfile) emitField(key, x string, t *typ, required bool) {
	path := strconv.Quote(key)
	if required {
		switch {
		case t.kind == tString:
			g.p("if %s == \"\" {", x)
			g.p("v.Path(%s).Message(%q)", path, "is required")
			g.p("} else {")
			g.emitValue(path, x, t, 0, true)
			g.p("}")
		case t.kind == tUuid:
			// the zero value is the Nil UUID, which therefore does not count as set
			g.p("if %s == (%s.UUID{}) {", x, g.use("uuid"))
			g.p("v.Path(%s).Message(%q)", path, "is required")
			g.p("} else {")
			g.p("v.Path(%s).Skip()", path)
			g.p("}")
		case nilable(t):
			g.p("if %s == nil {", x)
			g.p("v.Path(%s).Message(%q)", path, "is required")
			g.p("} else {")
			g.emitValue(path, x, t, 0, true)
			g.p("}")
		default:
			g.emitValue(path, x, t, 0, true)
		}
		return
	}
	if !needsValidation(t) {
		g.p("v.Path(%s).Skip()", path)
		return
	}
	val := x
	if !nilable(t) {
		val = "(*" + x + ")"
	}
	g.p("if %s == nil {", x)
	g.p("v.Path(%s).Skip()", path)
	g.p("} else {")
	g.emitValue(path, val, t, 0, true)
	g.p("}")
}

func (g *gfile) genEnum(n *named) {
	g.body.WriteString(typeDoc(n.name, n.description))
	g.p("type %s string", n.name)
	g.p("")
	g.p("const (")
	for _, v := range n.enum {
		g.p("%s%s %s = %q", n.name, goName(v), n.name, v)
	}
	g.p(")")
	g.p("")
	g.p("// IsValid reports whether e is one of the values of the contract")
	g.p("func (e %s) IsValid() bool {", n.name)
	g.p("switch e {")
	var consts []string
	for _, v := range n.enum {
		consts = append(consts, n.name+goName(v))
	}
	g.p("case %s:", strings.Join(consts, ", "))
	g.p("return true")
	g.p("}")
	g.p("return false")
	g.p("}")
	g.p("")
}

func (g *gfile) genMap(n *named) {
	g.body.WriteString(typeDoc(n.name, n.description))
	g.p("type %s map[string]%s", n.name, g.goType(n.mapValue))
	g.p("")
	g.p("// jonsonOpenapiValidate applies the rules of the contract")
	g.p("func (m %s) jonsonOpenapiValidate(v *%s.Validator) {", n.name, g.jonson())
	if needsValidation(n.mapValue) {
		g.p("for k, e := range m {")
		g.emitValue("k", "e", n.mapValue, 1, false)
		g.p("}")
	}
	g.p("}")
	g.p("")
	g.validateDefault("m", n.name, false)
}

func (g *gfile) genStruct(n *named) {
	g.body.WriteString(typeDoc(n.name, n.description))
	g.p("type %s struct {", n.name)
	if n.isParams {
		g.p("%s.Params", g.jonson())
	}
	for _, p := range n.props {
		g.body.WriteString(comment("", p.description))
		tag := p.key
		if !p.required {
			tag += ",omitempty"
		}
		g.p("%s %s `json:%q`", p.goName, g.fieldType(p.t, p.required), tag)
	}
	g.p("}")
	g.p("")
	g.p("// jonsonOpenapiValidate applies the rules of the contract")
	g.p("func (p *%s) jonsonOpenapiValidate(v *%s.Validator) {", n.name, g.jonson())
	for _, p := range n.props {
		g.emitField(p.key, "p."+p.goName, p.t, p.required)
	}
	g.p("}")
	g.p("")
	g.validateDefault("p", n.name, true)
}

func (g *gfile) genSchemas(list []*named) {
	for _, n := range list {
		if n.excluded {
			continue
		}
		switch n.kind {
		case nkEnum:
			g.genEnum(n)
		case nkMap:
			g.genMap(n)
		default:
			g.genStruct(n)
		}
	}
}

func (g *gfile) genErrors(errs []*apiError) {
	if len(errs) == 0 {
		return
	}
	g.p("var (")
	for _, e := range errs {
		g.p("Err%s = &%s.Error{Code: %d, Message: %q}", e.name, g.jonson(), e.code, e.message)
	}
	g.p(")")
	g.p("")
}

func roleType(role string) string {
	if role == "public" {
		return "Public"
	}
	return "Private"
}

func (g *gfile) rpcSignature(op *rpcOp) string {
	j := g.jonson()
	httpMethod := "HttpPost"
	if op.method == "get" {
		httpMethod = "HttpGet"
	}
	sig := fmt.Sprintf("%s(ctx *%s.Context, _ *%s.%s, _ %s.%s", op.goName, j, j, roleType(op.role), j, httpMethod)
	if op.params != nil {
		sig += ", p *" + op.params.name
	}
	sig += ")"
	if op.result != nil {
		return sig + " (*" + op.result.name + ", error)"
	}
	return sig + " error"
}

func (g *gfile) httpSignature(op *httpOp) string {
	j := g.jonson()
	sig := fmt.Sprintf("%s(ctx *%s.Context, _ *%s.%s, w *%s.HttpResponseWriter", op.goName, j, j, roleType(op.role), j)
	if httpHasParams(op) {
		sig += ", p *" + op.goName + "HttpParams"
	}
	return sig + ") error"
}

func httpHasParams(op *httpOp) bool {
	return len(op.params) > 0 || op.body != nil
}

func methodDoc(name, desc, deprecated string) string {
	out := comment("", name+" "+firstLower1(desc))
	if deprecated != "" {
		out += "//\n// Deprecated: " + deprecated + "\n"
	}
	return out
}

func (g *gfile) genSystem(s *system) {
	if len(s.rpc) > 0 || !s.hasHttp {
		g.p("// %sContract is the contract of the system %s: every method of the contract must be", s.typeName, s.name)
		g.p("// implemented by *%s.", s.typeName)
		g.p("type %sContract interface {", s.typeName)
		for _, op := range s.rpc {
			g.body.WriteString(methodDoc(op.goName, op.description, op.deprecated))
			g.p("%s", g.rpcSignature(op))
		}
		g.p("}")
		g.p("")
		g.p("var _ %sContract = (*%s)(nil)", s.typeName, s.typeName)
		g.p("")
	}
	if len(s.rpc) > 0 {
		g.p("// JonsonMethodDescriptions returns the operation descriptions of the contract, e.g. for MCP tools")
		g.p("func (*%s) JonsonMethodDescriptions() map[string]string {", s.typeName)
		g.p("return map[string]string{")
		for _, op := range s.rpc {
			g.p("%s: %s,", strconv.Quote(strings.TrimPrefix(op.path, "/")), strconv.Quote(strings.TrimSpace(op.description)))
		}
		g.p("}")
		g.p("}")
		g.p("")
		g.p("var _ %s.MethodDescriber = (*%s)(nil)", g.jonson(), s.typeName)
		g.p("")
	}
	if s.hasHttp {
		g.genHttp(s)
	}
}

func (g *gfile) genHttp(s *system) {
	j := g.jonson()
	g.p("// %sHttpContract is the contract of the raw HTTP handlers of the system %s: every method", s.typeName, s.name)
	g.p("// of the contract must be implemented by *%sHttp. Register them with Register%sHttp.", s.typeName, s.typeName)
	g.p("type %sHttpContract interface {", s.typeName)
	for _, op := range s.http {
		g.body.WriteString(methodDoc(op.goName, op.description, op.deprecated))
		g.p("%s", g.httpSignature(op))
	}
	g.p("}")
	g.p("")
	g.p("var _ %sHttpContract = (*%sHttp)(nil)", s.typeName, s.typeName)
	g.p("")

	for _, op := range s.http {
		if !httpHasParams(op) {
			continue
		}
		name := op.goName + "HttpParams"
		g.p("// %s holds the parameters of %s %s", name, op.method, op.path)
		g.p("type %s struct {", name)
		for _, par := range op.params {
			g.body.WriteString(comment("", par.description))
			g.p("%s %s", par.goName, g.fieldType(par.t, par.required))
		}
		if op.body != nil {
			g.p("Body %s", g.goType(&typ{kind: tRef, ref: op.body}))
		}
		g.p("}")
		g.p("")
		// the handler checks presence and conversion; the contract rules here only check the constraints of present values
		g.p("// jonsonOpenapiValidate applies the rules of the contract")
		g.p("func (p *%s) jonsonOpenapiValidate(v *%s.Validator) {", name, j)
		for _, par := range op.params {
			if par.required && par.t.kind == tUuid {
				g.emitField(par.name, "p."+par.goName, par.t, true) // the Nil UUID counts as missing, as in a JSON body
			} else if par.required {
				g.emitValue(strconv.Quote(par.name), "p."+par.goName, par.t, 0, true)
			} else {
				g.emitField(par.name, "p."+par.goName, par.t, false)
			}
		}
		if op.body != nil {
			g.emitField("body", "p.Body", &typ{kind: tRef, ref: op.body}, false)
		}
		g.p("}")
		g.p("")
		g.validateDefault("p", name, true)
		g.genHttpParse(op)
	}

	g.p("// Register%sHttp registers the raw HTTP handlers of the system %s", s.typeName, s.name)
	g.p("func Register%sHttp(h *%s.HttpRegexpHandler, impl %sHttpContract) {", s.typeName, j, s.typeName)
	for i, op := range s.http {
		if i > 0 {
			g.p("")
		}
		g.genHttpHandler(op)
	}
	g.p("}")
	g.p("")
	g.helpers["invalid"] = true
}

func templateRegexp(segs []segment, sys string) string {
	var b strings.Builder
	b.WriteString("^/" + sys)
	for _, s := range segs {
		b.WriteString("/")
		if s.param != "" {
			b.WriteString("([^/]+)")
		} else {
			b.WriteString(s.literal)
		}
	}
	b.WriteString("$")
	return b.String()
}

// parseScalar emits code converting the string expression src into dst of type t
func (g *gfile) parseScalar(dst, src, name string, t *typ) {
	conv := func(fn, bits, gotype string) {
		g.p("if x, err := %s.%s(%s, %s); err != nil {", g.use("strconv"), fn, src, bits)
		g.p("errs = append(errs, jonsonOpenapiInvalid(%q, %q))", name, "must be a "+map[string]string{"ParseInt": "valid integer", "ParseFloat": "valid number", "ParseBool": "boolean"}[fn])
		g.p("} else {")
		g.p("%s = %s(x)", dst, gotype)
		g.p("}")
	}
	switch t.kind {
	case tString:
		g.p("%s = %s", dst, src)
	case tUuid:
		g.p("if x, err := %s.Parse(%s); err != nil {", g.use("uuid"), src)
		g.p("errs = append(errs, jonsonOpenapiInvalid(%q, %q))", name, "must be a valid uuid")
		g.p("} else {")
		g.p("%s = x", dst)
		g.p("}")
	case tInt32:
		conv("ParseInt", "10, 32", "int32")
	case tInt64:
		conv("ParseInt", "10, 64", "int64")
	case tFloat32:
		conv("ParseFloat", "32", "float32")
	case tFloat64:
		conv("ParseFloat", "64", "float64")
	case tBool:
		g.p("if x, err := %s.ParseBool(%s); err != nil {", g.use("strconv"), src)
		g.p("errs = append(errs, jonsonOpenapiInvalid(%q, %q))", name, "must be a boolean")
		g.p("} else {")
		g.p("%s = x", dst)
		g.p("}")
	}
}

// genHttpParse writes the method that fills the params of a raw HTTP handler from the request; it owns presence
// and conversion, the constraints are checked afterwards by JonsonValidate
func (g *gfile) genHttpParse(op *httpOp) {
	j := g.jonson()
	name := op.goName + "HttpParams"
	g.p("// jonsonOpenapiParse fills p from the path, the query and the body of the request; it returns the errors of")
	g.p("// missing and non-convertible values")
	g.p("func (p *%s) jonsonOpenapiParse(ctx *%s.Context, parts *%s.HttpRegexpMatchedParts, r *%s.HttpRequest) []*%s.Error {", name, j, j, j, j)
	g.p("var errs []*%s.Error", j)
	idx := 0
	for _, s := range op.segs {
		if s.param == "" {
			continue
		}
		idx++
		for _, par := range op.params {
			if par.in == "path" && par.name == s.param {
				g.parseScalar("p."+par.goName, fmt.Sprintf("parts.Parts[%d]", idx), par.name, par.t)
			}
		}
	}
	hasQuery := false
	for _, par := range op.params {
		hasQuery = hasQuery || par.in == "query"
	}
	if hasQuery {
		g.p("q := r.URL.Query()")
	}
	for _, par := range op.params {
		if par.in != "query" {
			continue
		}
		key := strconv.Quote(par.name)
		switch {
		case par.t.kind == tArray && par.t.items.kind == tString:
			g.p("p.%s = q[%s]", par.goName, key)
			if par.required {
				g.p("if !q.Has(%s) {", key)
				g.p("errs = append(errs, jonsonOpenapiInvalid(%s, %q))", key, "is required")
				g.p("}")
			}
		case par.t.kind == tArray:
			g.p("for _, s := range q[%s] {", key)
			g.p("var e %s", g.goType(par.t.items))
			g.parseScalar("e", "s", par.name, par.t.items)
			g.p("p.%s = append(p.%s, e)", par.goName, par.goName)
			g.p("}")
			if par.required {
				g.p("if !q.Has(%s) {", key)
				g.p("errs = append(errs, jonsonOpenapiInvalid(%s, %q))", key, "is required")
				g.p("}")
			}
		case par.required:
			g.p("if !q.Has(%s) {", key)
			g.p("errs = append(errs, jonsonOpenapiInvalid(%s, %q))", key, "is required")
			g.p("} else {")
			g.parseScalar("p."+par.goName, "q.Get("+key+")", par.name, par.t)
			g.p("}")
		case par.t.kind == tString:
			g.p("if q.Has(%s) {", key)
			g.p("e := q.Get(%s)", key)
			g.p("p.%s = &e", par.goName)
			g.p("}")
		default:
			g.p("if q.Has(%s) {", key)
			g.p("var e %s", g.goType(par.t))
			g.parseScalar("e", "q.Get("+key+")", par.name, par.t)
			g.p("p.%s = &e", par.goName)
			g.p("}")
		}
	}
	if op.body != nil {
		g.p("if b, err := %s.ReadAll(r.Body); err != nil {", g.use("io"))
		// jonson's own errors (e.g. ErrRequestTooLarge of MaxBytes) keep their code and HTTP status
		g.p("if je := (*%s.Error)(nil); %s.As(err, &je) {", j, g.use("errors"))
		g.p("panic(je)")
		g.p("}")
		g.p("errs = append(errs, jonsonOpenapiInvalid(%q, %q))", "body", "cannot be read")
		g.p("} else if len(b) > 0 {")
		target := "&p.Body"
		if op.body.kind == nkStruct {
			g.p("p.Body = &%s{}", g.qual(op.body))
			target = "p.Body"
		}
		g.p("d := %s.RequireJsonHandler(ctx).NewDecoder(%s.NewReader(b))", j, g.use("bytes"))
		// the body holds exactly one JSON value: a second Decode must hit the end
		g.p("if err := d.Decode(%s); err != nil || d.Decode(new(any)) != %s.EOF {", target, g.use("io"))
		g.p("errs = append(errs, jonsonOpenapiInvalid(%q, %q))", "body", "is not valid JSON for "+op.body.name)
		g.p("}")
		if op.bodyNeeded {
			g.p("} else {")
			g.p("errs = append(errs, jonsonOpenapiInvalid(%q, %q))", "body", "is required")
		}
		g.p("}")
	}
	g.p("return errs")
	g.p("}")
	g.p("")
}

func (g *gfile) genHttpHandler(op *httpOp) {
	j := g.jonson()
	g.p("h.RegisterRegexp(%s.MustCompile(%s), func(ctx *%s.Context, w *%s.HttpResponseWriter, parts *%s.HttpRegexpMatchedParts, r *%s.HttpRequest) {",
		g.use("regexp"), "`"+templateRegexp(op.segs, op.system)+"`", j, j, j, j)
	g.p("if r.Method != %q {", op.method)
	g.p("panic(%s.ErrServerMethodNotAllowed)", j)
	g.p("}")
	g.p("caller := %s.Require%s(ctx)", j, roleType(op.role))
	if !httpHasParams(op) {
		g.p("if err := impl.%s(ctx, caller, w); err != nil {", op.goName)
		g.p("panic(err)")
		g.p("}")
		g.p("}).WithRpcMethod(%q)", op.rpcMethod)
		return
	}
	g.helpers["params"] = true
	g.p("p := jonsonOpenapiParams(ctx, parts, r, &%sHttpParams{})", op.goName)
	g.p("if err := impl.%s(ctx, caller, w, p); err != nil {", op.goName)
	g.p("panic(err)")
	g.p("}")
	g.p("}).WithRpcMethod(%q)", op.rpcMethod)
}

func (g *gfile) genHelpers() {
	for i, p := range g.patterns {
		g.p("var jonsonOpenapiPattern%d = %s.MustCompile(%s)", i, g.use("regexp"), strconv.Quote(p))
	}
	if len(g.patterns) > 0 {
		g.p("")
	}
	// RFC 3339 full-date, date-time and full-time (with offset); fractional seconds are accepted on parse
	layouts := map[string]string{"date": "time.DateOnly", "date-time": "time.RFC3339", "time": `"15:04:05Z07:00"`}
	for _, f := range []string{"date", "date-time", "time"} {
		if g.helpers[f] {
			g.use("time")
			g.p("func %s(s string) bool {", helperName(f))
			g.p("_, err := time.Parse(%s, s)", layouts[f])
			g.p("return err == nil")
			g.p("}")
			g.p("")
		}
	}
	if g.helpers["params"] {
		j := g.jonson()
		g.helpers["invalid"] = true
		g.p("// jonsonOpenapiParams parses and validates the params of a raw HTTP handler; it panics with ErrInvalidParams")
		g.p("func jonsonOpenapiParams[P interface {")
		g.p("%s.ValidatedParams", j)
		g.p("jonsonOpenapiParse(*%s.Context, *%s.HttpRegexpMatchedParts, *%s.HttpRequest) []*%s.Error", j, j, j, j)
		g.p("}](ctx *%s.Context, parts *%s.HttpRegexpMatchedParts, r *%s.HttpRequest, p P) P {", j, j, j)
		g.p("if errs := p.jonsonOpenapiParse(ctx, parts, r); len(errs) > 0 {")
		g.p("panic(%s.ErrInvalidParams.CloneWithData(&%s.ErrorData{Details: errs}))", j, j)
		g.p("}")
		g.p("if err := %s.Validate(ctx, %s.RequireSecret(ctx), p); err != nil {", j, j)
		g.p("panic(err)")
		g.p("}")
		g.p("return p")
		g.p("}")
		g.p("")
	}
	if g.helpers["invalid"] {
		j := g.jonson()
		g.p("func jonsonOpenapiInvalid(path, message string) *%s.Error {", j)
		g.p("return &%s.Error{Code: %s.ErrInvalidParams.Code, Message: message, Data: &%s.ErrorData{Path: []string{path}}}", j, j, j)
		g.p("}")
		g.p("")
	}
}

// render returns the formatted generated file
func (g *gfile) render() ([]byte, error) {
	gen := "// Code generated by jonson-openapi; DO NOT EDIT.\n\n//go:generate go run " + g.o.jonsonPath + "/cmd/generate"
	if g.o.jonsonPath != defaultJonsonPath {
		gen += " -jonson=" + g.o.jonsonPath
	}
	return g.renderWith(gen + "\n\n")
}

func (g *gfile) renderWith(header string) ([]byte, error) {
	var head bytes.Buffer
	head.WriteString(header)
	head.WriteString("package " + g.pkgName + "\n\n")
	if len(g.imports) > 0 {
		var std, other []string
		for _, p := range sortedKeys(g.imports) {
			if strings.Contains(strings.SplitN(p, "/", 2)[0], ".") {
				other = append(other, p)
			} else {
				std = append(std, p)
			}
		}
		head.WriteString("import (\n")
		for i, group := range [][]string{std, other} {
			if i == 1 && len(std) > 0 && len(other) > 0 {
				head.WriteString("\n")
			}
			for _, p := range group {
				name := g.imports[p]
				if name != p[strings.LastIndex(p, "/")+1:] {
					head.WriteString("\t" + name + " " + strconv.Quote(p) + "\n")
				} else {
					head.WriteString("\t" + strconv.Quote(p) + "\n")
				}
			}
		}
		head.WriteString(")\n\n")
	}
	src := append(head.Bytes(), g.body.Bytes()...)
	out, err := format.Source(src)
	if err != nil {
		return src, fmt.Errorf("format %s: %w", g.pkg, err)
	}
	return out, nil
}

const defaultJonsonPath = "github.com/doejon/jonson"

// generate returns all generated files: absolute path -> content
func generate(c *contract, o *genOpts) (map[string][]byte, error) {
	files := map[string][]byte{}
	add := func(g *gfile) error {
		g.genHelpers()
		b, err := g.render()
		if err != nil {
			return err
		}
		files[filepath.Join(o.pkgDir(g.pkg), genFile)] = b
		return nil
	}
	globals := newGfile(o, pkgGlobals, "globals")
	globals.genSchemas(c.byPkg[pkgGlobals])
	if err := add(globals); err != nil {
		return nil, err
	}
	common := newGfile(o, pkgCommon, "common")
	common.genErrors(c.errors)
	common.genSchemas(c.byPkg[pkgCommon])
	if err := add(common); err != nil {
		return nil, err
	}
	for _, s := range c.sortedSystems() {
		g := newGfile(o, s.name, s.pkgName)
		g.genErrors(s.errors)
		g.genSchemas(c.byPkg[s.name])
		g.genSystem(s)
		if err := add(g); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// stubs returns the stub files that do not exist yet
func stubs(c *contract, o *genOpts) (map[string][]byte, error) {
	files := map[string][]byte{}
	for _, s := range c.sortedSystems() {
		dir := o.pkgDir(s.name)
		decl, err := declared(dir)
		if err != nil {
			return nil, err
		}
		// write returns false if the file exists already
		write := func(name string, g *gfile) (bool, error) {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				return false, nil // never overwrite
			}
			b, err := g.renderStub()
			files[p] = b
			return true, err
		}
		// the receiver is the type's initial, unless it collides with the fixed parameter names p and w
		recv := strings.ToLower(s.typeName[:1])
		if recv == "p" || recv == "w" {
			recv = "s"
		}
		// endpoint writes the stub of one endpoint into <fn>.v<N>.go and its test into <fn>.v<N>_test.go.
		// The stub refers to the contract method's doc comment instead of copying it, so the two never differ.
		// It also holds the JonsonValidate of the endpoint's params (if any), right above the method, so the
		// endpoint's own rules have a place from the start; the default is then not generated.
		endpoint := func(base, typ, contract, goName, params string, sig func(g *gfile) string) error {
			if !decl[typ+"."+goName] {
				g := newGfile(o, s.name, s.pkgName)
				withValidate := params != "" && !decl[params+".JonsonValidate"]
				if withValidate {
					g.p("// JonsonValidate applies the rules of the contract to the params of %s; add the rules of this", goName)
					g.p("// endpoint below.")
					g.p("func (p *%s) JonsonValidate(v *%s.Validator) {", params, g.jonson())
					g.p("p.jonsonOpenapiValidate(v)")
					g.p("}")
					g.p("")
				}
				g.p("// %s implements [%s.%s].", goName, contract, goName)
				g.p("func (%s *%s) %s {", recv, typ, sig(g))
				g.p("panic(\"not implemented\")")
				g.p("}")
				written, err := write(base+".go", g)
				if err != nil {
					return err
				}
				if written && withValidate {
					if o.custom == nil {
						o.custom = map[string]map[string]bool{}
					}
					if o.custom[s.name] == nil {
						o.custom[s.name] = map[string]bool{}
					}
					o.custom[s.name][params] = true
				}
			}
			if decl["Test"+goName] {
				return nil
			}
			g := newGfile(o, s.name, s.pkgName)
			g.use("testing")
			g.p("func Test%s(t *testing.T) {", goName)
			g.p("t.Skip(\"not implemented\")")
			g.p("}")
			_, err := write(base+"_test.go", g)
			return err
		}

		if (len(s.rpc) > 0 || !s.hasHttp) && !decl[s.typeName] {
			g := newGfile(o, s.name, s.pkgName)
			g.p("// %s implements %sContract", s.typeName, s.typeName)
			g.p("type %s struct{}", s.typeName)
			g.p("")
			g.p("func New%s() *%s {", s.typeName, s.typeName)
			g.p("return &%s{}", s.typeName)
			g.p("}")
			if _, err := write(s.name+".go", g); err != nil {
				return nil, err
			}
		}
		for _, op := range s.rpc {
			params := ""
			if op.params != nil {
				params = op.params.name
			}
			err := endpoint(path.Base(op.path), s.typeName, s.typeName+"Contract", op.goName, params,
				func(g *gfile) string { return g.rpcSignature(op) })
			if err != nil {
				return nil, err
			}
		}
		if !s.hasHttp {
			continue
		}
		if !decl[s.typeName+"Http"] {
			g := newGfile(o, s.name, s.pkgName)
			g.p("// %sHttp implements %sHttpContract", s.typeName, s.typeName)
			g.p("type %sHttp struct{}", s.typeName)
			if _, err := write(s.name+".http.go", g); err != nil {
				return nil, err
			}
		}
		for _, op := range s.http {
			params := ""
			if httpHasParams(op) {
				params = op.goName + "HttpParams"
			}
			err := endpoint(path.Base(op.rpcMethod), s.typeName+"Http", s.typeName+"HttpContract", op.goName, params,
				func(g *gfile) string { return g.httpSignature(op) })
			if err != nil {
				return nil, err
			}
		}
	}
	return files, nil
}

// declared returns the handwritten declarations of a package directory: type names, function names and
// methods as <Type>.<Method>
func declared(dir string) (map[string]bool, error) {
	out := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), ".gen.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				for _, sp := range d.Specs {
					if ts, ok := sp.(*ast.TypeSpec); ok {
						out[ts.Name.Name] = true
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil || len(d.Recv.List) == 0 {
					out[d.Name.Name] = true
					continue
				}
				t := d.Recv.List[0].Type
				if st, ok := t.(*ast.StarExpr); ok {
					t = st.X
				}
				if id, ok := t.(*ast.Ident); ok {
					out[id.Name+"."+d.Name.Name] = true
				}
			}
		}
	}
	return out, nil
}

func (g *gfile) renderStub() ([]byte, error) {
	return g.renderWith("")
}
