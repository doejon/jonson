package jonson

import (
	"context"
	"reflect"
	"testing"
)

func TestRootContext(t *testing.T) {

	type test struct {
		name    string
		root    context.Context
		context func() *Context
	}

	tests := []*test{
		{
			name: "nil ctx",
			root: nil,
			context: func() *Context {
				return NewContext(nil, nil, nil)
			},
		},
		{
			name: "TODO ctx",
			root: context.TODO(),
			context: func() *Context {
				return NewContext(context.TODO(), nil, nil)
			},
		},
		{
			name: "background ctx",
			root: context.Background(),
			context: func() *Context {
				return NewContext(context.Background(), nil, nil)
			},
		},

		{
			name: "background ctx, cloned",
			root: context.Background(),
			context: func() *Context {
				return NewContext(context.Background(), nil, nil).Clone()
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			out := test.context().RootContext()
			if out != test.root {
				t.Fatal("expected root context to equal generated context")
			}
		})
	}

}

func TestClone(t *testing.T) {

	t.Run("a cloned context is not the same as the original context", func(t *testing.T) {
		ctx := NewContext(context.TODO(), nil, nil)
		cloned := ctx.Clone()

		if ctx == cloned {
			t.Fatal("cloned must not be the same as context")
		}
	})

}

type failingFinalizer struct{ err error }

func (f *failingFinalizer) Finalize([]error) error { return f.err }

func TestFinalizeKeepsDetails(t *testing.T) {
	fac := NewFactory()
	mh := NewMethodHandler(fac, NewDebugSecret(), nil)
	ctx := NewContext(context.Background(), fac, mh)
	ctx.StoreValue(reflect.TypeFor[*failingFinalizer](), &failingFinalizer{err: ErrUnauthorized})

	err := ctx.Finalize(ErrInvalidParams)
	jerr, ok := err.(*Error)
	if !ok || jerr.Data == nil || len(jerr.Data.Details) != 2 {
		t.Fatalf("expected 2 details, got %#v", err)
	}
	if jerr.Data.Details[0].Code != ErrInvalidParams.Code || jerr.Data.Details[1].Code != ErrUnauthorized.Code {
		t.Fatalf("unexpected details: %v, %v", jerr.Data.Details[0], jerr.Data.Details[1])
	}
}
