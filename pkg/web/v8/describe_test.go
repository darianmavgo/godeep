package v8

import (
	"context"
	"testing"
)

// The names of objects in error messages, as V8 14 and later has them.
func TestObjectsInErrors(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	for of, want := range map[string]string{
		`{}`:                          "#<Object>",
		`{toString() { return "x" }}`: "[object Object]",
		`new (class A {})`:            "#<A>",
		`Object.create(null)`:         "[object Object]",
		`new Date(0)`:                 "[object Date]",
		`new Map`:                     "#<Map>",
		`/x/`:                         "[object RegExp]",
		`(function* () {})()`:         "[object Generator]",
		`{[Symbol.toStringTag]: "T"}`: "#<Object>",
		`{[Symbol.toStringTag]: "T", toString: () => ""}`: "[object T]",
	} {
		v, err := iso.Eval(context.Background(), `try { Reflect.construct(`+of+`) } catch (e) { e.message }`)
		if err != nil || v.ToString() != want+" is not a constructor" {
			t.Errorf("%s: %s %v, want %s", of, v.ToString(), err, want)
		}
	}
}
