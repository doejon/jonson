package main

import (
	"go/token"
	"regexp"
	"strconv"
	"unicode"

	"github.com/doejon/jonson"
)

// file kinds
type fileKind int

const (
	fkMain   fileKind = iota // <systems>/<system>/<system>.yaml
	fkHttp                   // <systems>/<system>/<system>.http.yaml
	fkSystem                 // any other file in a system folder
	fkCommon                 // files directly in <systems>
	fkGlobal                 // $ref targets outside <systems>
)

// keys of the shared packages; system packages use their folder name, which never contains a slash
const (
	pkgCommon  = "models/common"
	pkgGlobals = "models/globals"
)

type cfile struct {
	abs    string
	disp   string // path shown in diagnostics
	kind   fileKind
	system string // system folder name for fkMain, fkHttp, fkSystem
	root   *obj
	oas    string // OpenAPI minor version: "3.0", "3.1" or "3.2"
}

// jsonSchema reports whether the file uses the JSON Schema 2020-12 dialect of OpenAPI 3.1 and later
func (f *cfile) jsonSchema() bool { return f.oas != "" && f.oas != "3.0" }

// pkg returns the generated package the file's schemas belong to:
// the system folder name, pkgCommon or pkgGlobals.
func (f *cfile) pkg() string {
	switch f.kind {
	case fkCommon:
		return pkgCommon
	case fkGlobal:
		return pkgGlobals
	}
	return f.system
}

func (f *cfile) shared() bool {
	return f.kind == fkCommon || f.kind == fkGlobal
}

type namedKind int

const (
	nkStruct namedKind = iota
	nkEnum
	nkMap
)

// named is a named schema, generated as a Go type
type named struct {
	file        *cfile
	ptr         string
	node        *obj
	pkg         string
	name        string
	kind        namedKind
	description string

	props    []*prop
	mapValue *typ
	enum     []string

	isParams bool
	excluded bool // error schemas, not generated
	refs     []*named
}

type prop struct {
	key, goName string
	t           *typ
	required    bool
	description string
}

type tkind int

const (
	tString tkind = iota
	tUuid         // string with format uuid, uuid.UUID of the standard library
	tBytes
	tInt32
	tInt64
	tFloat32
	tFloat64
	tBool
	tAny
	tArray
	tMap
	tRef
)

type typ struct {
	kind   tkind
	format string
	items  *typ   // tArray
	value  *typ   // tMap
	ref    *named // tRef
	enum   []string

	minLength, maxLength, minItems, maxItems *int
	minimum, maximum                         *float64
	exclMin, exclMax                         bool
	pattern                                  string
}

type rpcOp struct {
	system, fn  string
	version     int
	goName      string
	path        string
	method      string // get or post
	role        string // private or public
	params      *named
	result      *named
	description string
	deprecated  string // deprecation message, "" if not deprecated
}

type httpParam struct {
	name, in, goName string
	t                *typ
	required         bool
	description      string
}

type segment struct {
	literal string
	param   string
}

type httpOp struct {
	system      string
	path        string
	segs        []segment
	method      string // upper case
	goName      string
	rpcMethod   string
	role        string
	params      []*httpParam
	body        *named
	bodyNeeded  bool
	description string
	deprecated  string
}

type apiError struct {
	name, message string
	code          int
}

// system is everything generated into one system package
type system struct {
	name     string // folder name
	typeName string // PascalCase
	pkgName  string // lower camel
	rpc      []*rpcOp
	http     []*httpOp
	hasHttp  bool
	errors   []*apiError
}

func httpStatusOf(e *jonson.Error) int {
	return jonson.HttpStatusCode(e)
}

// predefined jonson errors, in the order of the conventions
type predefinedError struct {
	name string
	err  *jonson.Error
}

var predefinedErrors = []predefinedError{
	{"Parse", jonson.ErrParse},
	{"InvalidParams", jonson.ErrInvalidParams},
	{"MethodNotFound", jonson.ErrMethodNotFound},
	{"Internal", jonson.ErrInternal},
	{"ServerMethodNotAllowed", jonson.ErrServerMethodNotAllowed},
	{"Unauthorized", jonson.ErrUnauthorized},
	{"Unauthenticated", jonson.ErrUnauthenticated},
	{"TooManyRequests", jonson.ErrTooManyRequests},
	{"RequestTooLarge", jonson.ErrRequestTooLarge},
}

func isReservedCode(code int) bool {
	return code > -33000 && code <= -32000
}

var (
	reKebab       = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	rePascal      = regexp.MustCompile(`^[A-Z][a-zA-Z0-9]*$`)
	reCamel       = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*$`)
	reSnake       = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	reUpperSnake  = regexp.MustCompile(`^[A-Z][A-Z0-9]*(_[A-Z0-9]+)*$`)
	reLower       = regexp.MustCompile(`^[a-z][a-z0-9]*$`)
	reRpcPath     = regexp.MustCompile(`^/([^/]+)/([^/]+)\.v([0-9]+)$`)
	reVersion     = regexp.MustCompile(`^[1-9][0-9]*$`)
	reMethodSch   = regexp.MustCompile(`V[0-9]+(Params|Result)$`)
	reUntilDate   = regexp.MustCompile(`supported until [0-9]{4}-[0-9]{2}-[0-9]{2}`)
	reOperation   = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*V[1-9][0-9]*$`)
	regexpLiteral = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

func firstUpper(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func firstLower(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// goName converts a contract key (camelCase, snake_case, kebab-case) to an exported Go name
func goName(s string) string {
	return jonson.ToPascalCase(s)
}

// systemNames returns the type and package name of a system folder; ok is false
// in case the folder name cannot be mapped (RegisterSystem must derive the same name).
func systemNames(folder string) (typeName, pkgName string, ok bool) {
	if !reKebab.MatchString(folder) {
		return "", "", false
	}
	typeName = jonson.ToPascalCase(folder)
	pkgName = firstLower(typeName)
	if jonson.ToKebabCase(typeName) != folder || token.IsKeyword(pkgName) {
		return "", "", false
	}
	return typeName, pkgName, true
}

// methodGoName returns the Go method name of <fn>.v<N>; ok is false in case
// jonson would not map the Go name back to the same method.
func methodGoName(fn string, version int) (string, bool) {
	if !reKebab.MatchString(fn) {
		return "", false
	}
	name := jonson.ToPascalCase(fn) + "V" + itoa(version)
	m, v := jonson.SplitGoMethodName(name)
	return name, m == fn && v == uint64(version)
}

// enumStyles returns the case styles a value matches
func enumStyles(v string) map[string]bool {
	out := map[string]bool{}
	if reUpperSnake.MatchString(v) {
		out["UPPER_CASE"] = true
	}
	if reLower.MatchString(v) {
		out["lowercase"] = true
	}
	if reCamel.MatchString(v) {
		out["camelCase"] = true
	}
	if reSnake.MatchString(v) {
		out["snake_case"] = true
	}
	return out
}

func itoa(i int) string {
	return strconv.Itoa(i)
}
