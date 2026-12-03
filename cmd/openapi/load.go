package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// contract is the parsed and checked contract of one service
type contract struct {
	d          *diags
	systemsDir string // absolute
	files      map[string]*cfile
	order      []*cfile // stable order of files

	systemNames []string
	schemas     map[string]map[string]*named // file abs -> name -> schema
	byPkg       map[string][]*named          // generated package -> schemas, in contract order
	systems     map[string]*system
	errors      []*apiError // service-wide (errors.yaml)

	examples []pendingExample
}

type pendingExample struct {
	file  *cfile
	ptr   string
	value any
	t     *typ
}

// isContract reports whether the file at p is a contract file; .yml is rejected, so a file is never ignored silently
func (c *contract) isContract(p string) bool {
	if strings.HasSuffix(p, ".yml") {
		c.d.add(c.display(p), "", "contract files use the extension .yaml")
	}
	return strings.HasSuffix(p, ".yaml")
}

func (c *contract) display(abs string) string {
	if wd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(wd, abs); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(abs)
}

// load reads the systems folder of one service
func load(systemsDir string) *contract {
	abs, err := filepath.Abs(systemsDir)
	c := &contract{
		d:          &diags{},
		systemsDir: abs,
		files:      map[string]*cfile{},
		schemas:    map[string]map[string]*named{},
		byPkg:      map[string][]*named{},
		systems:    map[string]*system{},
	}
	if err != nil {
		c.d.add(systemsDir, "", "%s", err)
		return c
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		c.d.add(c.display(abs), "", "cannot read systems folder: %s", err)
		return c
	}
	for _, e := range entries {
		p := filepath.Join(abs, e.Name())
		if e.IsDir() {
			c.loadSystem(e.Name(), p)
			continue
		}
		if c.isContract(p) {
			c.addFile(p, fkCommon, "")
		}
	}
	if _, ok := c.files[filepath.Join(abs, "errors.yaml")]; !ok {
		c.d.add(c.display(filepath.Join(abs, "errors.yaml")), "", "every service needs an errors.yaml defining ApiError")
	}
	c.loadReferencedFiles()
	return c
}

func (c *contract) loadSystem(name, dir string) {
	disp := c.display(dir)
	if _, _, ok := systemNames(name); !ok {
		c.d.add(disp, "", "system folder name %q must match [a-z][a-z0-9]*(-[a-z0-9]+)* and map to a Go package name", name)
		return
	}
	c.systemNames = append(c.systemNames, name)
	entries, err := os.ReadDir(dir)
	if err != nil {
		c.d.add(disp, "", "%s", err)
		return
	}
	hasMain := false
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.IsDir() {
			c.d.add(c.display(p), "", "folders inside a system folder are not allowed")
			continue
		}
		if !c.isContract(p) {
			continue
		}
		kind := fkSystem
		switch e.Name() {
		case name + ".yaml":
			kind = fkMain
			hasMain = true
		case name + ".http.yaml":
			kind = fkHttp
		}
		c.addFile(p, kind, name)
	}
	if !hasMain {
		c.d.add(disp, "", "system %q needs a main file %s.yaml", name, name)
	}
}

func (c *contract) addFile(abs string, kind fileKind, sys string) *cfile {
	if f, ok := c.files[abs]; ok {
		return f
	}
	f := &cfile{abs: abs, disp: c.display(abs), kind: kind, system: sys}
	c.files[abs] = f
	c.order = append(c.order, f)
	if strings.HasSuffix(abs, "-common.yaml") {
		c.d.add(f.disp, "", "the suffix -common.yaml is not allowed, use -commons.yaml")
	}
	v, err := readYaml(abs)
	if err != nil {
		c.d.add(f.disp, "", "cannot read yaml: %s", err)
		f.root = &obj{m: map[string]any{}}
		return f
	}
	root, ok := v.(*obj)
	if !ok {
		c.d.add(f.disp, "", "the document must be a mapping")
		root = &obj{m: map[string]any{}}
	}
	f.root = root
	return f
}

// loadReferencedFiles loads all files outside the systems folder that are $ref targets
func (c *contract) loadReferencedFiles() {
	for i := 0; i < len(c.order); i++ {
		f := c.order[i]
		walkRefs(f.root, func(ref string) {
			file, _, ok := strings.Cut(ref, "#")
			if !ok || file == "" {
				return
			}
			target := filepath.Clean(filepath.Join(filepath.Dir(f.abs), filepath.FromSlash(file)))
			if _, loaded := c.files[target]; loaded {
				return
			}
			if c.inside(target) {
				// inside the systems folder, but not loaded: reported when resolving
				return
			}
			if _, err := os.Stat(target); err != nil {
				return // reported when resolving
			}
			c.addFile(target, fkGlobal, "")
		})
	}
	sort.Strings(c.systemNames)
}

func (c *contract) inside(abs string) bool {
	rel, err := filepath.Rel(c.systemsDir, abs)
	// compare whole path segments: a file named ..shared.yaml is inside
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func walkRefs(v any, fn func(string)) {
	switch x := v.(type) {
	case *obj:
		for _, k := range x.keys {
			if k == "$ref" {
				if s, ok := x.m[k].(string); ok {
					fn(s)
				}
				continue
			}
			walkRefs(x.m[k], fn)
		}
	case []any:
		for _, e := range x {
			walkRefs(e, fn)
		}
	}
}

// resolveRef resolves a schema $ref of file f. It reports invalid and invisible targets.
func (c *contract) resolveRef(f *cfile, p, ref string) *named {
	file, frag, ok := strings.Cut(ref, "#")
	if !ok || !strings.HasPrefix(frag, "/components/schemas/") || strings.Count(frag, "/") != 3 {
		c.d.add(f.disp, p, "$ref %q must point to #/components/schemas/<Name>", ref)
		return nil
	}
	name := strings.TrimPrefix(frag, "/components/schemas/")
	target := f
	if file != "" {
		abs := filepath.Clean(filepath.Join(filepath.Dir(f.abs), filepath.FromSlash(file)))
		t, ok := c.files[abs]
		if !ok {
			c.d.add(f.disp, p, "$ref %q: file not found or not part of the contract", ref)
			return nil
		}
		target = t
	}
	n, ok := c.schemas[target.abs][name]
	if !ok {
		c.d.add(f.disp, p, "$ref %q: schema %s not found in %s", ref, name, target.disp)
		return nil
	}
	if !visible(f, target) {
		c.d.add(f.disp, p, "$ref %q: schemas of %s are not visible from this file", ref, target.disp)
		return nil
	}
	return n
}

// visible reports whether schemas of target can be used from f
func visible(f, target *cfile) bool {
	switch target.kind {
	case fkGlobal:
		return true
	case fkCommon:
		return f.kind != fkGlobal
	}
	return !f.shared() && f.system == target.system
}
