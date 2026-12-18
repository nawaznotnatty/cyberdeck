package expr

import (
"errors"
"testing"
)

func TestContractExprFixes(t *testing.T) {
// 1. Unary ! precedence must bind tighter than &&
ce, err := Compile("!a && b", VarSchema{"a": KindBool, "b": KindBool})
if err != nil {
t.Fatalf("Compile(!a && b): %v", err)
}
v, err := ce.Eval(map[string]Value{
"a": {Kind: KindBool, Bool: false},
"b": {Kind: KindBool, Bool: false},
})
if err != nil {
t.Fatalf("Eval(!false && false): %v", err)
}
if v.Kind != KindBool || v.Bool != false {
t.Fatalf("!false && false = %+v, want false (got !(false && false) bug)", v)
}

// 2. Binary +/- without spaces must not be swallowed by parseNumber
for _, tc := range []struct {
src  string
want float64
}{
{"10-5", 5},
{"1+2", 3},
{"1e2+5", 105},
{"1e-2+1", 1.01},
} {
p, err := Compile(tc.src, nil)
if err != nil {
t.Fatalf("Compile(%q): %v", tc.src, err)
}
got, err := p.Eval(nil)
if err != nil || got.Float != tc.want {
t.Fatalf("Eval(%q) = (%+v, %v), want %v", tc.src, got, err, tc.want)
}
}

// 3. Unclosed function call must fail to compile
if _, err := Compile("min(1, 2", nil); err == nil {
t.Fatal(`Compile("min(1, 2") succeeded, want parse error`)
}

// 4. Divide-by-zero and overflow must return typed *EvalError
for _, src := range []string{"1 / 0", "5 % 0", "1e308 * 10"} {
p, err := Compile(src, nil)
if err != nil {
t.Fatalf("Compile(%q): %v", src, err)
}
_, err = p.Eval(nil)
var evalErr *EvalError
if !errors.As(err, &evalErr) {
t.Fatalf("Eval(%q) error = %T (%v), want *EvalError", src, err, err)
}
}

// 5. Cache.Invalidate(widgetID) must evict registered SHA-256 keys from byKey
c := NewCache()
s := VarSchema{"cpu": KindNumber}
p, err := Compile("cpu > 80", s)
if err != nil {
t.Fatalf("Compile: %v", err)
}
k := ComputeCacheKey("cpu > 80", s)
c.Set(k, s, p)
c.RegisterWidget("w1", k)
c.Invalidate("w1")
if _, ok := c.Get(k, s); ok {
t.Fatal(`Cache.Invalidate("w1") failed to evict registered key from byKey`)
}
}
