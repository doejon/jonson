package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"
)

// obj is a yaml mapping that keeps the order of its keys, so the generated code
// follows the order of the contract.
type obj struct {
	keys []string
	m    map[string]any
}

func (o *obj) get(k string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.m[k]
	return v, ok
}

func (o *obj) has(k string) bool {
	_, ok := o.get(k)
	return ok
}

func (o *obj) obj(k string) (*obj, bool) {
	v, ok := o.get(k)
	if !ok {
		return nil, false
	}
	x, ok := v.(*obj)
	return x, ok
}

func (o *obj) str(k string) (string, bool) {
	v, ok := o.get(k)
	if !ok {
		return "", false
	}
	x, ok := v.(string)
	return x, ok
}

func (o *obj) boolean(k string) bool {
	v, _ := o.get(k)
	b, _ := v.(bool)
	return b
}

// readYaml reads a yaml file into *obj, []any and scalars.
func readYaml(path string) (any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil {
		return nil, err
	}
	if len(n.Content) == 0 {
		return &obj{m: map[string]any{}}, nil
	}
	return convert(n.Content[0])
}

func convert(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.MappingNode:
		o := &obj{m: map[string]any{}}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			if _, dup := o.m[k]; dup {
				return nil, fmt.Errorf("line %d: duplicate key %q", n.Content[i].Line, k)
			}
			v, err := convert(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			o.keys = append(o.keys, k)
			o.m[k] = v
		}
		return o, nil
	case yaml.SequenceNode:
		out := []any{}
		for _, c := range n.Content {
			v, err := convert(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.AliasNode:
		return convert(n.Alias)
	case yaml.ScalarNode:
		var v any
		if err := n.Decode(&v); err != nil {
			return nil, fmt.Errorf("line %d: %w", n.Line, err)
		}
		// normalize integers, so callers only deal with int and float64
		if i, ok := v.(int64); ok {
			v = int(i)
		}
		return v, nil
	}
	return nil, fmt.Errorf("line %d: unsupported yaml node", n.Line)
}

// ptr appends escaped JSON pointer segments.
func ptr(base string, segs ...string) string {
	for _, s := range segs {
		s = strings.ReplaceAll(s, "~", "~0")
		s = strings.ReplaceAll(s, "/", "~1")
		base += "/" + s
	}
	return base
}

// diag is a single convention violation.
type diag struct {
	file, ptr, msg string
}

type diags struct {
	list []diag
}

func (d *diags) add(file, p, format string, args ...any) {
	if p == "" {
		p = "/"
	}
	d.list = append(d.list, diag{file: file, ptr: p, msg: fmt.Sprintf(format, args...)})
}

func (d *diags) sorted() []diag {
	out := append([]diag{}, d.list...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].file != out[j].file {
			return out[i].file < out[j].file
		}
		return out[i].ptr < out[j].ptr
	})
	// drop exact duplicates
	res := out[:0]
	for i, v := range out {
		if i > 0 && v == out[i-1] {
			continue
		}
		res = append(res, v)
	}
	return res
}

func (d diag) String() string {
	return d.file + "#" + d.ptr + ": " + d.msg
}
