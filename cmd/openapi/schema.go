package main

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var prohibitedKeys = []string{
	"oneOf", "anyOf", "allOf", "not", "discriminator",
	"if", "then", "else", "contains", "minContains", "maxContains",
	"unevaluatedProperties", "unevaluatedItems", "patternProperties", "dependencies", "propertyNames",
}

var allowedSchemaKeys = map[string]bool{
	"type": true, "format": true, "description": true, "title": true, "enum": true,
	"properties": true, "required": true, "additionalProperties": true, "items": true,
	"minLength": true, "maxLength": true, "minimum": true, "maximum": true,
	"exclusiveMinimum": true, "exclusiveMaximum": true, "minItems": true, "maxItems": true,
	"pattern": true, "example": true, "examples": true, "contentEncoding": true, "deprecated": true,
	"x-lint-allow-empty-properties": true, "x-lint-allow-snake-case": true,
	"x-lint-ignore-no-nested-obj": true, "x-lint-ignore-format": true,
}

// namedUnsupported are the keywords of allowedSchemaKeys that only apply to properties, items and map values
var namedUnsupported = []string{"format", "contentEncoding", "minLength", "maxLength", "minimum", "maximum",
	"exclusiveMinimum", "exclusiveMaximum", "minItems", "maxItems", "pattern", "items"}

var allowedFormats = map[string]map[string]bool{
	"integer": {"int32": true, "int64": true},
	"number":  {"float": true, "double": true},
	"string": {"uuid": true, "uri": true, "hostname": true, "ipv4": true, "ipv6": true, "date": true,
		"date-time": true, "time": true, "password": true, "byte": true, "binary": true},
}

// indexSchemas registers all component schemas of all files, so refs can be resolved
// independently of their order.
func (c *contract) indexSchemas() {
	for _, f := range c.order {
		c.schemas[f.abs] = map[string]*named{}
		comps, ok := f.root.obj("components")
		if !ok {
			if f.root.has("components") {
				c.d.add(f.disp, "/components", "components must be a mapping")
			}
			continue
		}
		for _, k := range comps.keys {
			if k != "schemas" && (f.shared() || !strings.HasPrefix(k, "x-")) {
				c.d.add(f.disp, ptr("/components", k), "only components.schemas is supported")
			}
		}
		schemas, ok := comps.obj("schemas")
		if !ok {
			if comps.has("schemas") {
				c.d.add(f.disp, "/components/schemas", "components.schemas must be a mapping")
			}
			continue
		}
		for _, name := range schemas.keys {
			p := ptr("/components/schemas", name)
			node, ok := schemas.m[name].(*obj)
			if !ok {
				c.d.add(f.disp, p, "schema must be a mapping")
				continue
			}
			if !rePascal.MatchString(name) {
				c.d.add(f.disp, p, "schema name must be PascalCase (^[A-Z][a-zA-Z0-9]*$)")
			}
			if f.shared() && reMethodSch.MatchString(name) {
				c.d.add(f.disp, p, "%s is named like a method's params or result and belongs to its system", name)
			}
			n := &named{file: f, ptr: p, node: node, pkg: f.pkg(), name: name}
			switch {
			case node.has("enum"):
				n.kind = nkEnum
			case !node.has("properties") && node.has("additionalProperties") && node.m["additionalProperties"] != false:
				n.kind = nkMap
			}
			c.schemas[f.abs][name] = n
		}
	}
	c.checkUniqueNames()
}

// checkUniqueNames makes sure every schema name exists once within its namespace:
// a system sees its own schemas, common and globals; common sees common and globals.
func (c *contract) checkUniqueNames() {
	byPkg := map[string][]*named{}
	for _, f := range c.order {
		for _, name := range sortedKeys(c.schemas[f.abs]) {
			n := c.schemas[f.abs][name]
			byPkg[n.pkg] = append(byPkg[n.pkg], n)
		}
	}
	check := func(pkgs ...string) {
		seen := map[string]*named{}
		for _, pkg := range pkgs {
			for _, n := range byPkg[pkg] {
				if prev, ok := seen[n.name]; ok {
					if prev.pkg == pkgs[0] || n.pkg == pkgs[0] || len(pkgs) == 1 {
						c.d.add(n.file.disp, n.ptr, "schema name %s is already defined in %s; reference it instead", n.name, prev.file.disp)
					}
					continue
				}
				seen[n.name] = n
			}
		}
	}
	check(pkgGlobals)
	check(pkgCommon, pkgGlobals)
	for _, s := range c.systemNames {
		check(s, pkgCommon, pkgGlobals)
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// parseSchemas parses all named schemas into types
func (c *contract) parseSchemas() {
	for _, f := range c.order {
		comps, _ := f.root.obj("components")
		schemas, _ := comps.obj("schemas")
		if schemas == nil {
			continue
		}
		for _, name := range schemas.keys {
			n, ok := c.schemas[f.abs][name]
			if !ok {
				continue
			}
			c.parseNamed(n)
			c.byPkg[n.pkg] = append(c.byPkg[n.pkg], n)
		}
	}
}

func (c *contract) checkProhibited(f *cfile, p string, node *obj) {
	for _, k := range prohibitedKeys {
		if node.has(k) {
			c.d.add(f.disp, ptr(p, k), "%s is not allowed; use explicit objects with optional keys or separate endpoints", k)
		}
	}
	if node.has("nullable") {
		c.d.add(f.disp, ptr(p, "nullable"), "nullable is not allowed; leave the key out of required instead")
	}
}

func (c *contract) checkKeys(f *cfile, p string, node *obj) {
	for _, k := range node.keys {
		if allowedSchemaKeys[k] || k == "nullable" || k == "$ref" || (strings.HasPrefix(k, "x-") && !strings.HasPrefix(k, "x-lint-")) {
			continue
		}
		prohibited := false
		for _, pk := range prohibitedKeys {
			prohibited = prohibited || pk == k
		}
		if !prohibited {
			c.d.add(f.disp, ptr(p, k), "keyword %s is not supported", k)
		}
	}
	if !f.jsonSchema() {
		for k, use := range map[string]string{"examples": "example", "contentEncoding": "format: byte"} {
			if node.has(k) {
				c.d.add(f.disp, ptr(p, k), "%s needs OpenAPI 3.1 or later; in %s use %s", k, f.oas, use)
			}
		}
	} else if node.has("example") {
		c.d.add(f.disp, ptr(p, "example"), "example is deprecated in OpenAPI %s; use examples: [ ... ]", f.oas)
	}
}

func (c *contract) parseNamed(n *named) {
	f, p, node := n.file, n.ptr, n.node
	n.description, _ = node.str("description")
	c.checkProhibited(f, p, node)
	c.checkKeys(f, p, node)
	if node.has("$ref") {
		c.d.add(f.disp, p, "a component schema must not be a $ref")
		return
	}
	c.collectExample(f, p, node, func() *typ { return &typ{kind: tRef, ref: n} })
	// enums, maps and objects become Go types without a format or constraints, so these keywords would be dropped
	for _, k := range namedUnsupported {
		if node.has(k) {
			c.d.add(f.disp, ptr(p, k), "%s is not supported on a component schema (an object, a map or a string enum)", k)
		}
	}

	tp, hasType := node.get("type")
	if n.kind == nkEnum {
		if hasType && tp != "string" {
			c.d.add(f.disp, ptr(p, "type"), "only string enums are supported")
		}
		n.enum = c.parseEnum(f, ptr(p, "enum"), node.m["enum"])
		return
	}
	if tp != "object" {
		c.d.add(f.disp, ptr(p, "type"), "a component schema needs exactly type: object (or must be a string enum)")
	}
	ap, hasAP := node.get("additionalProperties")
	if n.kind == nkMap {
		n.mapValue = c.parseAdditional(f, ptr(p, "additionalProperties"), ap, n.name+"Value", n)
		return
	}
	if hasAP && ap != false {
		c.d.add(f.disp, ptr(p, "additionalProperties"), "properties and additionalProperties together cannot be mapped to Go")
	}
	props, hasProps := node.obj("properties")
	if !hasProps {
		if node.has("properties") {
			c.d.add(f.disp, ptr(p, "properties"), "properties must be a mapping")
		} else if !node.boolean("x-lint-allow-empty-properties") {
			c.d.add(f.disp, p, "an object needs properties (or x-lint-allow-empty-properties: true)")
		}
	}
	c.parseProps(n, props)
}

func (c *contract) parseProps(n *named, props *obj) {
	f, p, node := n.file, n.ptr, n.node
	if props == nil {
		props = &obj{m: map[string]any{}}
	}
	snake := node.boolean("x-lint-allow-snake-case")
	required := map[string]bool{}
	if rv, ok := node.get("required"); ok {
		list, ok := rv.([]any)
		if !ok {
			c.d.add(f.disp, ptr(p, "required"), "required must be a list")
		}
		for _, r := range list {
			s, ok := r.(string)
			switch {
			case !ok:
				c.d.add(f.disp, ptr(p, "required"), "required may only contain strings")
			case required[s]:
				c.d.add(f.disp, ptr(p, "required"), "%s is listed twice", s)
			case !props.has(s):
				c.d.add(f.disp, ptr(p, "required"), "%s is not a property", s)
			}
			required[s] = true
		}
	}
	goNames := map[string]string{}
	for _, key := range props.keys {
		pp := ptr(p, "properties", key)
		if !reCamel.MatchString(key) && !(snake && reSnake.MatchString(key)) {
			c.d.add(f.disp, pp, "property keys must be camelCase (^[a-z][a-zA-Z0-9]*$)")
		}
		pn, ok := props.m[key].(*obj)
		if !ok {
			c.d.add(f.disp, pp, "property must be a mapping")
			continue
		}
		t := c.parseType(f, pp, pn, n.name+goName(key), n)
		if t == nil {
			continue
		}
		if t.kind != tRef {
			c.checkNameFormat(f, pp, key, t, pn.boolean("x-lint-ignore-format"))
		}
		gn := goName(key)
		if prev, ok := goNames[gn]; ok {
			c.d.add(f.disp, pp, "property %s maps to the same Go field %s as %s", key, gn, prev)
			continue
		}
		goNames[gn] = key
		desc, _ := pn.str("description")
		n.props = append(n.props, &prop{key: key, goName: gn, t: t, required: required[key], description: desc})
	}
}

// parseType parses a property, item or map value schema
func (c *contract) parseType(f *cfile, p string, node *obj, inlineName string, owner *named) *typ {
	if r, ok := node.get("$ref"); ok {
		for _, k := range node.keys {
			if k != "$ref" {
				if k == "description" {
					c.d.add(f.disp, ptr(p, k), "a $ref property must not have a sibling description")
				} else {
					c.d.add(f.disp, ptr(p, k), "a $ref must not have siblings")
				}
			}
		}
		s, _ := r.(string)
		target := c.resolveRef(f, ptr(p, "$ref"), s)
		if target == nil {
			return nil
		}
		owner.refs = append(owner.refs, target)
		return &typ{kind: tRef, ref: target}
	}
	c.checkProhibited(f, p, node)
	c.checkKeys(f, p, node)
	if node.has("contentEncoding") && node.m["type"] != "string" {
		c.d.add(f.disp, ptr(p, "contentEncoding"), "contentEncoding is only supported on strings")
	}

	tv, ok := node.get("type")
	ts, isStr := tv.(string)
	if _, isList := tv.([]any); isList {
		c.d.add(f.disp, ptr(p, "type"), "type lists and null are not supported; use exactly one type and leave optional keys out of required")
		return nil
	}
	if !ok || !isStr {
		c.d.add(f.disp, ptr(p, "type"), "exactly one type is required")
		return nil
	}
	format, _ := node.str("format")
	if node.has("format") {
		if format == "byte" && f.jsonSchema() {
			c.d.add(f.disp, ptr(p, "format"), "format byte is not part of OpenAPI %s; use contentEncoding: base64", f.oas)
		} else if ts == "boolean" {
			c.d.add(f.disp, ptr(p, "format"), "booleans take no format")
		} else if format == "email" {
			c.d.add(f.disp, ptr(p, "format"), "format email is not allowed, use a plain string")
		} else if !allowedFormats[ts][format] {
			c.d.add(f.disp, ptr(p, "format"), "format %q is not allowed for type %s", format, ts)
		}
	}
	t := &typ{format: format}
	switch ts {
	case "string":
		t.kind = tString
		switch format {
		case "byte":
			t.kind = tBytes
		case "uuid":
			t.kind = tUuid
		}
		if enc, ok := node.get("contentEncoding"); ok {
			if enc != "base64" || node.has("format") {
				c.d.add(f.disp, ptr(p, "contentEncoding"), "contentEncoding must be base64, without a format")
			}
			t.kind = tBytes
		}
	case "integer":
		t.kind = tInt64
		if format == "int32" {
			t.kind = tInt32
		}
	case "number":
		t.kind = tFloat64
		if format == "float" {
			t.kind = tFloat32
		}
	case "boolean":
		t.kind = tBool
	case "array":
		t.kind = tArray
		items, ok := node.obj("items")
		if !ok {
			c.d.add(f.disp, ptr(p, "items"), "arrays need items")
			return nil
		}
		t.items = c.parseType(f, ptr(p, "items"), items, inlineName+"Item", owner)
		if t.items == nil {
			return nil
		}
	case "object":
		ap, hasAP := node.get("additionalProperties")
		if hasAP && ap != false && !node.has("properties") {
			t.kind = tMap
			t.value = c.parseAdditional(f, ptr(p, "additionalProperties"), ap, inlineName+"Value", owner)
			if t.value == nil {
				return nil
			}
			break
		}
		if !node.boolean("x-lint-ignore-no-nested-obj") {
			c.d.add(f.disp, p, "inline nested objects are not allowed; create a named schema and $ref it")
			return nil
		}
		// escape hatch: the inline object becomes a named type <Parent><Key>
		n := &named{file: f, ptr: p, node: node, pkg: owner.pkg, name: inlineName}
		if existing := c.lookupPkgName(owner.pkg, inlineName); existing != nil {
			c.d.add(f.disp, p, "the inline object would be named %s, which already exists", inlineName)
			return nil
		}
		c.parseNamed(n)
		c.byPkg[n.pkg] = append(c.byPkg[n.pkg], n)
		owner.refs = append(owner.refs, n)
		return &typ{kind: tRef, ref: n}
	default:
		c.d.add(f.disp, ptr(p, "type"), "unknown type %q", ts)
		return nil
	}
	c.parseConstraints(f, p, node, t)
	if node.has("enum") {
		if t.kind == tUuid {
			c.d.add(f.disp, ptr(p, "enum"), "enum is not supported on format uuid")
		} else if t.kind != tString {
			c.d.add(f.disp, ptr(p, "enum"), "only string enums are supported")
		} else {
			t.enum = c.parseEnum(f, ptr(p, "enum"), node.m["enum"])
		}
	}
	c.collectExample(f, p, node, func() *typ { return t })
	return t
}

func (c *contract) lookupPkgName(pkg, name string) *named {
	for _, n := range c.byPkg[pkg] {
		if n.name == name {
			return n
		}
	}
	for _, f := range c.order {
		if f.pkg() == pkg {
			if n, ok := c.schemas[f.abs][name]; ok {
				return n
			}
		}
	}
	return nil
}

func (c *contract) parseAdditional(f *cfile, p string, ap any, inlineName string, owner *named) *typ {
	if ap == true {
		return &typ{kind: tAny}
	}
	node, ok := ap.(*obj)
	if !ok {
		c.d.add(f.disp, p, "additionalProperties must be true or a schema")
		return nil
	}
	return c.parseType(f, p, node, inlineName, owner)
}

func intPtr(v any) (*int, bool) {
	switch x := v.(type) {
	case int:
		return &x, true
	case float64:
		if x == math.Trunc(x) {
			i := int(x)
			return &i, true
		}
	}
	return nil, false
}

func floatPtr(v any) (*float64, bool) {
	switch x := v.(type) {
	case int:
		f := float64(x)
		return &f, true
	case float64:
		return &x, true
	}
	return nil, false
}

func (c *contract) parseConstraints(f *cfile, p string, node *obj, t *typ) {
	isStr := t.kind == tString
	isNum := t.kind == tInt32 || t.kind == tInt64 || t.kind == tFloat32 || t.kind == tFloat64
	isInt := t.kind == tInt32 || t.kind == tInt64
	ints := []struct {
		key string
		ok  bool
		dst **int
	}{
		{"minLength", isStr, &t.minLength},
		{"maxLength", isStr, &t.maxLength},
		{"minItems", t.kind == tArray, &t.minItems},
		{"maxItems", t.kind == tArray, &t.maxItems},
	}
	for _, x := range ints {
		v, ok := node.get(x.key)
		if !ok {
			continue
		}
		if !x.ok {
			c.d.add(f.disp, ptr(p, x.key), "%s is not supported for this type", x.key)
			continue
		}
		i, ok := intPtr(v)
		if !ok || *i < 0 {
			c.d.add(f.disp, ptr(p, x.key), "%s must be a non-negative integer", x.key)
			continue
		}
		*x.dst = i
	}
	if t.minItems != nil && t.maxItems != nil && *t.minItems > *t.maxItems {
		c.d.add(f.disp, ptr(p, "minItems"), "minItems must be <= maxItems")
	}
	if t.minLength != nil && t.maxLength != nil && *t.minLength > *t.maxLength {
		c.d.add(f.disp, ptr(p, "minLength"), "minLength must be <= maxLength")
	}
	for _, key := range []string{"minimum", "maximum"} {
		v, ok := node.get(key)
		if !ok {
			continue
		}
		if !isNum {
			c.d.add(f.disp, ptr(p, key), "%s is only supported for numbers", key)
			continue
		}
		fv, ok := floatPtr(v)
		if !ok || (isInt && *fv != math.Trunc(*fv)) {
			c.d.add(f.disp, ptr(p, key), "%s must be a number matching the type", key)
			continue
		}
		if msg := boundRange(t.kind, *fv); msg != "" {
			c.d.add(f.disp, ptr(p, key), "%s %s", key, msg)
			continue
		}
		if key == "minimum" {
			t.minimum = fv
		} else {
			t.maximum = fv
		}
	}
	for key, dst := range map[string]*bool{"exclusiveMinimum": &t.exclMin, "exclusiveMaximum": &t.exclMax} {
		v, ok := node.get(key)
		if !ok {
			continue
		}
		if f.jsonSchema() {
			// OpenAPI 3.1+: the exclusive bound is the number itself
			bound := map[string]**float64{"exclusiveMinimum": &t.minimum, "exclusiveMaximum": &t.maximum}[key]
			fv, ok := floatPtr(v)
			switch {
			case !isNum:
				c.d.add(f.disp, ptr(p, key), "%s is only supported for numbers", key)
			case !ok || (isInt && *fv != math.Trunc(*fv)):
				c.d.add(f.disp, ptr(p, key), "in OpenAPI %s, %s is the bound itself: a number matching the type", f.oas, key)
			case boundRange(t.kind, *fv) != "":
				c.d.add(f.disp, ptr(p, key), "%s %s", key, boundRange(t.kind, *fv))
			case *bound != nil:
				c.d.add(f.disp, ptr(p, key), "use either %s or %s, not both", strings.ToLower(key[9:10])+key[10:], key)
			default:
				*bound, *dst = fv, true
			}
			continue
		}
		b, isBool := v.(bool)
		base := map[string]bool{"exclusiveMinimum": t.minimum != nil, "exclusiveMaximum": t.maximum != nil}[key]
		if !isBool || !base {
			c.d.add(f.disp, ptr(p, key), "in OpenAPI 3.0, %s must be a boolean next to minimum/maximum", key)
			continue
		}
		*dst = b
	}
	if v, ok := node.get("pattern"); ok {
		s, isStrV := v.(string)
		if t.kind == tUuid {
			c.d.add(f.disp, ptr(p, "pattern"), "pattern is not supported on format uuid")
		} else if !isStr || !isStrV {
			c.d.add(f.disp, ptr(p, "pattern"), "pattern must be a string on a string")
		} else if _, err := regexp.Compile(s); err != nil {
			c.d.add(f.disp, ptr(p, "pattern"), "invalid pattern: %s", err)
		} else {
			t.pattern = s
		}
	}
}

// maxExactInt is the largest integer a float64 (and a JavaScript number) represents exactly
const maxExactInt = 1<<53 - 1

// boundRange returns why a minimum or maximum cannot be compared with a value of kind k, "" if it can
func boundRange(k tkind, f float64) string {
	switch k {
	case tInt32:
		if f < math.MinInt32 || f > math.MaxInt32 {
			return "must fit into integer/int32"
		}
	case tInt64:
		if math.Abs(f) > maxExactInt {
			return "must be between -9007199254740991 and 9007199254740991 (2^53-1)"
		}
	case tFloat32:
		if math.Abs(f) > math.MaxFloat32 {
			return "must fit into number/float"
		}
	}
	return ""
}

func (c *contract) parseEnum(f *cfile, p string, v any) []string {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		c.d.add(f.disp, p, "enum must be a non-empty list")
		return nil
	}
	var out []string
	var styles map[string]bool
	seen := map[string]bool{}
	consts := map[string]string{}
	for _, e := range list {
		s, ok := e.(string)
		if !ok || s == "" {
			c.d.add(f.disp, p, "enum values must be non-empty strings")
			continue
		}
		if seen[s] {
			c.d.add(f.disp, p, "enum value %q is listed twice", s)
			continue
		}
		seen[s] = true
		// styles narrows to the case styles all values so far share; a value that shares none is reported and
		// does not narrow it, so every later violation is reported too
		st := enumStyles(s)
		if styles == nil {
			if len(st) == 0 {
				c.d.add(f.disp, p, "enum value %q uses none of the case styles UPPER_CASE, lowercase, camelCase or snake_case", s)
			} else {
				styles = st
			}
		} else {
			common := map[string]bool{}
			for k := range styles {
				if st[k] {
					common[k] = true
				}
			}
			if len(common) == 0 {
				c.d.add(f.disp, p, "enum value %q does not use the case style of the first value (UPPER_CASE, lowercase, camelCase or snake_case)", s)
			} else {
				styles = common
			}
		}
		if prev, ok := consts[goName(s)]; ok {
			c.d.add(f.disp, p, "enum values %q and %q map to the same Go constant", prev, s)
		}
		consts[goName(s)] = s
		out = append(out, s)
	}
	return out
}

// leaf returns the innermost item type of arrays
func leaf(t *typ) *typ {
	for t.kind == tArray {
		t = t.items
	}
	return t
}

// checkNameFormat applies the name <-> type/format rules
func (c *contract) checkNameFormat(f *cfile, p, name string, t *typ, ignore bool) {
	if ignore {
		return
	}
	lt := leaf(t)
	if lt.kind == tRef {
		return
	}
	lower := strings.ToLower(name)
	is := func(kinds []tkind, format string) bool {
		for _, k := range kinds {
			if lt.kind == k && lt.format == format {
				return true
			}
		}
		return false
	}
	str := []tkind{tString, tUuid}
	switch {
	case strings.Contains(lower, "timestamp"):
		c.d.add(f.disp, p, "names containing timestamp are not allowed; use ...Ts (integer/int64)")
	case strings.HasSuffix(lower, "uuids"):
		c.d.add(f.disp, p, "names ending with uuids are not allowed; use ...Uuid (an array of uuids)")
	case name == "uuid" || strings.HasSuffix(name, "Uuid"):
		if !is(str, "uuid") {
			c.d.add(f.disp, p, "%s must be string/uuid", name)
		}
	case lt.format == "uuid":
		c.d.add(f.disp, p, "format uuid requires the name uuid or ...Uuid")
	case name == "ts" || strings.HasSuffix(name, "Ts"):
		if lt.kind != tInt64 || lt.format != "int64" {
			c.d.add(f.disp, p, "%s must be integer/int64", name)
		}
	case name == "datetime" || strings.HasSuffix(name, "Datetime"):
		if !is(str, "date-time") {
			c.d.add(f.disp, p, "%s must be string/date-time", name)
		}
	case name == "time" || strings.HasSuffix(name, "Time"):
		if !is(str, "time") {
			c.d.add(f.disp, p, "%s must be string/time", name)
		}
	case strings.Contains(lower, "password") || strings.Contains(lower, "token"):
		if !is(str, "password") {
			c.d.add(f.disp, p, "%s must be string/password", name)
		}
	}
}

func (c *contract) collectExample(f *cfile, p string, node *obj, t func() *typ) {
	if v, ok := node.get("example"); ok {
		c.examples = append(c.examples, pendingExample{file: f, ptr: ptr(p, "example"), value: v, t: t()})
	}
	if !f.jsonSchema() || !node.has("examples") {
		return
	}
	list, ok := node.m["examples"].([]any)
	if !ok {
		c.d.add(f.disp, ptr(p, "examples"), "examples of a schema must be a list")
		return
	}
	for i, v := range list {
		c.examples = append(c.examples, pendingExample{file: f, ptr: ptr(p, "examples", strconv.Itoa(i)), value: v, t: t()})
	}
}

// collectMediaExamples collects example and examples of a media type or parameter
func (c *contract) collectMediaExamples(f *cfile, p string, node *obj, t *typ) {
	if t == nil {
		return
	}
	if v, ok := node.get("example"); ok {
		c.examples = append(c.examples, pendingExample{file: f, ptr: ptr(p, "example"), value: v, t: t})
	}
	exs, ok := node.obj("examples")
	if !ok {
		if node.has("examples") {
			c.d.add(f.disp, ptr(p, "examples"), "examples must be a mapping")
		}
		return
	}
	for _, k := range exs.keys {
		ex, ok := exs.m[k].(*obj)
		if !ok || !ex.has("value") {
			c.d.add(f.disp, ptr(p, "examples", k), "an example needs a value")
			continue
		}
		c.examples = append(c.examples, pendingExample{file: f, ptr: ptr(p, "examples", k, "value"), value: ex.m["value"], t: t})
	}
}
