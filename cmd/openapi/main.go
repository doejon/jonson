// Command openapi generates jonson code from OpenAPI contracts (contract first).
// See REQUIREMENTS.md for the conventions and the generated code.
package main

import (
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func usage(w io.Writer) {
	fmt.Fprint(w, `usage:
  openapi generate -systems <dir> -out <dir> [-jonson <import path>] [-stubs]
  openapi scaffold -systems <dir> [-system <system>] [-http] [-openapi <version>]
`)
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "generate":
		fs := flag.NewFlagSet("generate", flag.ContinueOnError)
		fs.SetOutput(stderr)
		systems := fs.String("systems", "", "the systems folder of one service")
		out := fs.String("out", "", "the internal folder of the jonson server")
		jonsonPath := fs.String("jonson", defaultJonsonPath, "import path of jonson")
		withStubs := fs.Bool("stubs", false, "write implementation stubs for missing files")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *systems == "" || *out == "" {
			usage(stderr)
			return 2
		}
		return runGenerate(*systems, *out, *jonsonPath, *withStubs, stdout, stderr)
	case "scaffold":
		fs := flag.NewFlagSet("scaffold", flag.ContinueOnError)
		fs.SetOutput(stderr)
		systems := fs.String("systems", "", "the systems folder of one service")
		sys := fs.String("system", "", "system to scaffold")
		withHttp := fs.Bool("http", false, "also scaffold the system's .http.yaml")
		version := fs.String("openapi", "", "OpenAPI version of the new files: 3.0.x, 3.1.x or 3.2.x (default: the version of errors.yaml, else "+defaultOpenapi+")")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *systems == "" || (*withHttp && *sys == "") {
			usage(stderr)
			return 2
		}
		if err := scaffold(*systems, *sys, *version, *withHttp, stdout); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		return 0
	}
	usage(stderr)
	return 2
}

func runGenerate(systemsDir, out, jonsonPath string, withStubs bool, stdout, stderr io.Writer) int {
	absOut, err := filepath.Abs(out)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	base, err := importBase(absOut)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	o := &genOpts{out: absOut, importBase: base, jonsonPath: jonsonPath}

	c := check(systemsDir)
	checkModelImports(c, o)
	checkCustomValidators(c, o)
	if list := c.d.sorted(); len(list) > 0 {
		for _, d := range list {
			fmt.Fprintln(stderr, d)
		}
		fmt.Fprintf(stderr, "%d convention error(s), nothing written\n", len(list))
		return 1
	}
	// stubs first: the JonsonValidate they write replaces the generated default
	files := map[string][]byte{}
	if withStubs {
		files, err = stubs(c, o)
	}
	if err == nil {
		var gen map[string][]byte
		gen, err = generate(c, o)
		for k, v := range gen {
			files[k] = v
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	paths := sortedKeys(files)
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		if err := os.WriteFile(p, files[p], 0o644); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
	}
	for _, orphan := range orphans(c, o) {
		fmt.Fprintf(stderr, "warning: %s has no contract anymore; its files are kept\n", orphan)
	}
	return 0
}

// importBase returns the import path of dir, using the go.mod that contains it
func importBase(dir string) (string, error) {
	for d := dir; ; d = filepath.Dir(d) {
		b, err := os.ReadFile(filepath.Join(d, "go.mod"))
		if err == nil {
			mod := modulePath(b)
			if mod == "" {
				return "", fmt.Errorf("%s: no module line", filepath.Join(d, "go.mod"))
			}
			rel, err := filepath.Rel(d, dir)
			if err != nil {
				return "", err
			}
			if rel == "." {
				return mod, nil
			}
			return mod + "/" + filepath.ToSlash(rel), nil
		}
		if filepath.Dir(d) == d {
			return "", errors.New("no go.mod found for " + dir)
		}
	}
}

func modulePath(gomod []byte) string {
	for _, l := range strings.Split(string(gomod), "\n") {
		l = strings.TrimSpace(l)
		if rest, ok := strings.CutPrefix(l, "module"); ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
			rest, _, _ = strings.Cut(rest, "//") // a trailing comment; module paths never contain //
			rest = strings.TrimSpace(rest)
			if u, err := strconv.Unquote(rest); err == nil {
				return u
			}
			return rest
		}
	}
	return ""
}

// checkModelImports makes sure the shared model packages never import a system package
func checkModelImports(c *contract, o *genOpts) {
	systemsPrefix := o.importBase + "/systems/"
	for _, pkg := range []string{pkgGlobals, pkgCommon} {
		dir := o.pkgDir(pkg)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == genFile {
				continue
			}
			p := filepath.Join(dir, name)
			f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
			if err != nil {
				c.d.add(c.display(p), "", "cannot parse: %s", err)
				continue
			}
			for _, imp := range f.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				if strings.HasPrefix(path, systemsPrefix) || path == o.importBase+"/systems" {
					c.d.add(c.display(p), "import", "the shared model package must not import the system package %s", path)
				}
			}
		}
	}
}

// checkCustomValidators finds handwritten JonsonValidate methods of generated types. Their default is not
// generated, and they must call jonsonOpenapiValidate, so the rules of the contract always apply.
func checkCustomValidators(c *contract, o *genOpts) {
	o.custom = map[string]map[string]bool{}
	generated := map[string]map[string]bool{} // package -> types with generated contract rules
	addGen := func(pkg, name string) {
		if generated[pkg] == nil {
			generated[pkg] = map[string]bool{}
		}
		generated[pkg][name] = true
	}
	for _, list := range c.byPkg {
		for _, n := range list {
			if !n.excluded && n.kind != nkEnum {
				addGen(n.pkg, n.name)
			}
		}
	}
	for _, s := range c.systems {
		for _, op := range s.http {
			if httpHasParams(op) {
				addGen(s.name, op.goName+"HttpParams")
			}
		}
	}
	for _, pkg := range sortedKeys(generated) {
		dir := o.pkgDir(pkg)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, ".gen.go") {
				continue
			}
			p := filepath.Join(dir, name)
			f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
			if err != nil {
				c.d.add(c.display(p), "", "cannot parse: %s", err)
				continue
			}
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Name.Name != "JonsonValidate" || fn.Recv == nil || len(fn.Recv.List) == 0 {
					continue
				}
				t := fn.Recv.List[0].Type
				if star, ok := t.(*ast.StarExpr); ok {
					t = star.X
				}
				id, ok := t.(*ast.Ident)
				if !ok || !generated[pkg][id.Name] {
					continue
				}
				if o.custom[pkg] == nil {
					o.custom[pkg] = map[string]bool{}
				}
				o.custom[pkg][id.Name] = true
				if !validatorSignature(fn) {
					c.d.add(c.display(p), id.Name+".JonsonValidate",
						"a handwritten JonsonValidate must have the signature JonsonValidate(v *jonson.Validator), so it implements jonson.ValidatedParams")
				} else if !appliesContract(fn) {
					c.d.add(c.display(p), id.Name+".JonsonValidate",
						"a handwritten JonsonValidate must call jonsonOpenapiValidate(v) on its receiver as a statement of its body, so the rules of the contract apply")
				}
			}
		}
	}
}

// validatorSignature reports whether fn takes exactly one named *<pkg>.Validator and returns nothing
func validatorSignature(fn *ast.FuncDecl) bool {
	params := fn.Type.Params.List
	if len(params) != 1 || len(params[0].Names) != 1 || (fn.Type.Results != nil && len(fn.Type.Results.List) > 0) {
		return false
	}
	star, ok := params[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Validator"
}

// appliesContract reports whether the handwritten JonsonValidate fn calls <receiver>.jonsonOpenapiValidate(<its
// validator>) as a statement of its body, so the call cannot be skipped by a branch or made on another value
func appliesContract(fn *ast.FuncDecl) bool {
	if fn.Body == nil || len(fn.Recv.List[0].Names) == 0 || len(fn.Type.Params.List) == 0 || len(fn.Type.Params.List[0].Names) == 0 {
		return false
	}
	recv, validator := fn.Recv.List[0].Names[0].Name, fn.Type.Params.List[0].Names[0].Name
	for _, st := range fn.Body.List {
		es, ok := st.(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := es.X.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			continue
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "jonsonOpenapiValidate" {
			continue
		}
		x, okX := sel.X.(*ast.Ident)
		arg, okArg := call.Args[0].(*ast.Ident)
		if okX && okArg && x.Name == recv && arg.Name == validator {
			return true
		}
	}
	return false
}

// orphans returns system output folders with a generated file but without a contract
func orphans(c *contract, o *genOpts) []string {
	dir := filepath.Join(o.out, "systems")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, ok := c.systems[e.Name()]; ok {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, e.Name(), genFile)); err == nil {
			out = append(out, c.display(filepath.Join(dir, e.Name())))
		}
	}
	sort.Strings(out)
	return out
}
