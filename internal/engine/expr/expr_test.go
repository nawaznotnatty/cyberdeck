package expr

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestCompileAndEval(t *testing.T) {
	tests := []struct {
		name        string
		source      string
		schema      VarSchema
		vars        map[string]Value
		want        Value
		wantErr     bool
		errContains string
	}{
		{
			name:   "number literal",
			source: "42",
			schema: nil,
			vars:   nil,
			want:   Value{Kind: KindNumber, Float: 42},
		},
		{
			name:   "float literal",
			source: "3.14159",
			schema: nil,
			vars:   nil,
			want:   Value{Kind: KindNumber, Float: 3.14159},
		},
		{
			name:   "negative number",
			source: "-10",
			schema: nil,
			vars:   nil,
			want:   Value{Kind: KindNumber, Float: -10},
		},
		{
			name:   "boolean true",
			source: "true",
			schema: nil,
			vars:   nil,
			want:   Value{Kind: KindBool, Bool: true},
		},
		{
			name:   "boolean false",
			source: "false",
			schema: nil,
			vars:   nil,
			want:   Value{Kind: KindBool, Bool: false},
		},
		{
			name:   "string literal double quote",
			source: `"hello world"`,
			schema: nil,
			vars:   nil,
			want:   Value{Kind: KindString, String: "hello world"},
		},
		{
			name:   "string literal single quote",
			source: `'hello world'`,
			schema: nil,
			vars:   nil,
			want:   Value{Kind: KindString, String: "hello world"},
		},
		{
			name:   "string with escape sequences",
			source: `"line1\nline2\ttab"`,
			schema: nil,
			vars:   nil,
			want:   Value{Kind: KindString, String: "line1\nline2\ttab"},
		},
		{
			name:   "variable reference",
			source: "cpu_usage",
			schema: VarSchema{"cpu_usage": KindNumber},
			vars:   map[string]Value{"cpu_usage": {Kind: KindNumber, Float: 75.5}},
			want:   Value{Kind: KindNumber, Float: 75.5},
		},
		{
			name:        "undefined variable at compile time",
			source:      "unknown_var",
			schema:      VarSchema{"known_var": KindNumber},
			vars:        nil,
			want:        Value{},
			wantErr:     true,
			errContains: "undefined variable",
		},
		{
			name:        "undefined variable at eval time (no schema)",
			source:      "unknown_var",
			schema:      nil,
			vars:        map[string]Value{},
			want:        Value{},
			wantErr:     true,
			errContains: "undefined variable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, tt.schema)
			if err != nil {
				if tt.wantErr {
					if tt.errContains != "" && !strings.Contains(err.Error(), tt.errContains) {
						t.Errorf("error = %v, want containing %q", err, tt.errContains)
					}
					return
				}
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(tt.vars)
			if err != nil {
				if !tt.wantErr {
					t.Fatalf("Eval() error = %v", err)
				}
				if tt.errContains != "" && !strings.Contains(err.Error(), tt.errContains) {
					t.Errorf("error = %v, want containing %q", err, tt.errContains)
				}
				return
			}
			if tt.wantErr {
				t.Fatalf("expected error containing %q, got none", tt.errContains)
			}
			if !valuesEqual(got, tt.want) {
				t.Errorf("Eval() = %v (%T), want %v (%T)", got, got, tt.want, tt.want)
			}
		})
	}
}

func TestArithmeticOperators(t *testing.T) {
	tests := []struct {
		name        string
		source      string
		vars        map[string]Value
		want        float64
		wantErr     bool
		errContains string
	}{
		{"add", "10 + 5", nil, 15, false, ""},
		{"sub", "10 - 5", nil, 5, false, ""},
		{"mul", "10 * 5", nil, 50, false, ""},
		{"div", "10 / 5", nil, 2, false, ""},
		{"mod", "10 % 3", nil, 1, false, ""},
		{"complex", "(2 + 3) * 4 - 10 / 2", nil, 15, false, ""},
		{"negation", "-5", nil, -5, false, ""},
		{"subtraction negative result", "3 - 10", nil, -7, false, ""},
		{"division by zero", "10 / 0", nil, 0, true, "divide by zero"},
		{"modulo by zero", "10 % 0", nil, 0, true, "divide by zero"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, nil)
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(tt.vars)
			if tt.name == "division by zero" || tt.name == "modulo by zero" {
				if err == nil {
					t.Fatalf("expected division by zero error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			if got.Kind != KindNumber {
				t.Fatalf("expected number, got %s", got.Kind)
			}
			if math.Abs(got.Float-tt.want) > 1e-9 {
				t.Errorf("Eval() = %v, want %v", got.Float, tt.want)
			}
		})
	}
}

func TestComparisonOperators(t *testing.T) {
	tests := []struct {
		name   string
		source string
		vars   map[string]Value
		want   bool
	}{
		{"equal", "5 == 5", nil, true},
		{"not equal", "5 != 3", nil, true},
		{"less than", "3 < 5", nil, true},
		{"less equal", "5 <= 5", nil, true},
		{"greater than", "5 > 3", nil, true},
		{"greater equal", "5 >= 5", nil, true},
		{"comparison false", "5 < 3", nil, false},
		{"string concatenation", `"hello" + " world"`, nil, true},
		{"string equality", `"hello" == "hello"`, nil, true},
		{"string inequality", `"hello" != "world"`, nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, nil)
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(tt.vars)
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			if tt.name == "string concatenation" {
				if got.Kind != KindString {
					t.Fatalf("expected string, got %s", got.Kind)
				}
				if got.String != "hello world" {
					t.Errorf("Eval() = %q, want %q", got.String, "hello world")
				}
				return
			}
			if got.Kind != KindBool {
				t.Fatalf("expected bool, got %s", got.Kind)
			}
			if got.Bool != tt.want {
				t.Errorf("Eval() = %v, want %v", got.Bool, tt.want)
			}
		})
	}
}

func TestLogicalOperators(t *testing.T) {
	tests := []struct {
		name   string
		source string
		vars   map[string]Value
		want   bool
	}{
		{"and true true", "true && true", nil, true},
		{"and true false", "true && false", nil, false},
		{"and false true", "false && true", nil, false},
		{"and false false", "false && false", nil, false},
		{"or true false", "true || false", nil, true},
		{"or false true", "false || true", nil, true},
		{"or false false", "false || false", nil, false},
		{"not true", "!true", nil, false},
		{"not false", "!false", nil, true},
		{"complex logical", "true && false || true", nil, true},
		{"logical with comparison", "5 > 3 && 2 < 10", nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, nil)
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(tt.vars)
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			if got.Kind != KindBool {
				t.Fatalf("expected bool, got %s", got.Kind)
			}
			if got.Bool != tt.want {
				t.Errorf("Eval() = %v, want %v", got.Bool, tt.want)
			}
		})
	}
}

func TestTernaryOperator(t *testing.T) {
	tests := []struct {
		name   string
		source string
		schema VarSchema
		vars   map[string]Value
		want   Value
	}{
		{"ternary true branch", "true ? 1 : 0", nil, nil, Value{Kind: KindNumber, Float: 1}},
		{"ternary false branch", "false ? 1 : 0", nil, nil, Value{Kind: KindNumber, Float: 0}},
		{"ternary with comparison", "5 > 3 ? \"yes\" : \"no\"", nil, nil, Value{Kind: KindString, String: "yes"}},
		{"ternary nested", "true ? (false ? 1 : 2) : 3", nil, nil, Value{Kind: KindNumber, Float: 2}},
		{"ternary with variable", "cpu > 80 ? \"red\" : \"green\"", VarSchema{"cpu": KindNumber}, map[string]Value{"cpu": {Kind: KindNumber, Float: 90}}, Value{Kind: KindString, String: "red"}},
		{"ternary with variable low", "cpu > 80 ? \"red\" : \"green\"", VarSchema{"cpu": KindNumber}, map[string]Value{"cpu": {Kind: KindNumber, Float: 50}}, Value{Kind: KindString, String: "green"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, tt.schema)
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(tt.vars)
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			if !valuesEqual(got, tt.want) {
				t.Errorf("Eval() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBuiltInFunctions(t *testing.T) {
	tests := []struct {
		name    string
		source  string
		schema  VarSchema
		vars    map[string]Value
		want    Value
		wantErr bool
	}{
		{"min", "min(3, 7)", nil, nil, Value{Kind: KindNumber, Float: 3}, false},
		{"min reversed", "min(7, 3)", nil, nil, Value{Kind: KindNumber, Float: 3}, false},
		{"max", "max(3, 7)", nil, nil, Value{Kind: KindNumber, Float: 7}, false},
		{"max reversed", "max(7, 3)", nil, nil, Value{Kind: KindNumber, Float: 7}, false},
		{"clamp in range", "clamp(5, 0, 10)", nil, nil, Value{Kind: KindNumber, Float: 5}, false},
		{"clamp below", "clamp(-5, 0, 10)", nil, nil, Value{Kind: KindNumber, Float: 0}, false},
		{"clamp above", "clamp(15, 0, 10)", nil, nil, Value{Kind: KindNumber, Float: 10}, false},
		{"round normal", "round(3.4)", nil, nil, Value{Kind: KindNumber, Float: 3}, false},
		{"round half up", "round(3.5)", nil, nil, Value{Kind: KindNumber, Float: 4}, false},
		{"round away", "round(3.7)", nil, nil, Value{Kind: KindNumber, Float: 4}, false},
		{"contains true", `contains("hello world", "world")`, nil, nil, Value{Kind: KindBool, Bool: true}, false},
		{"contains false", `contains("hello world", "foo")`, nil, nil, Value{Kind: KindBool, Bool: false}, false},
		{"min with variables", "min(a, b)", VarSchema{"a": KindNumber, "b": KindNumber}, map[string]Value{"a": {Kind: KindNumber, Float: 10}, "b": {Kind: KindNumber, Float: 5}}, Value{Kind: KindNumber, Float: 5}, false},
		{"clamp with variables", "clamp(voltage, 0, 12)", VarSchema{"voltage": KindNumber}, map[string]Value{"voltage": {Kind: KindNumber, Float: 9}}, Value{Kind: KindNumber, Float: 9}, false},
		{"min wrong arg count", "min(1)", nil, nil, Value{}, true},
		{"max wrong arg count", "max(1, 2, 3)", nil, nil, Value{}, true},
		{"clamp wrong arg count", "clamp(1, 2)", nil, nil, Value{}, true},
		{"unknown function", "foo(1, 2)", nil, nil, Value{}, true},
		{"min type error", "min(1, \"hello\")", nil, nil, Value{}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, tt.schema)
			if err != nil {
				if tt.wantErr {
					return
				}
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(tt.vars)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			if !valuesEqual(got, tt.want) {
				t.Errorf("Eval() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSourceLengthLimit(t *testing.T) {
	longSource := ""
	for i := 0; i < 600; i++ {
		longSource += "a"
	}
	_, err := Compile(longSource, nil)
	if err == nil {
		t.Fatal("expected error for source exceeding max length")
	}
}

func TestASTDepthLimit(t *testing.T) {
	// Construct a very deeply nested expression
	var source strings.Builder
	for i := 0; i < 40; i++ {
		source.WriteString("((")
	}
	source.WriteString("1")
	for i := 0; i < 40; i++ {
		source.WriteString("))")
	}
	_, err := Compile(source.String(), nil)
	if err == nil {
		t.Fatal("expected error for AST depth exceeding limit")
	}
}

func TestTypeErrors(t *testing.T) {
	tests := []struct {
		name   string
		source string
		errOp  string
		errMsg string
	}{
		{"add number and string", "1 + \"hello\"", "+", "type mismatch"},
		{"sub strings", "\"a\" - \"b\"", "-", "type mismatch"},
		{"mul strings", "\"a\" * \"b\"", "*", "type mismatch"},
		{"div bool and number", "true / 2", "/", "type mismatch"},
		{"and with number", "1 && true", "&&", "type mismatch"},
		{"less than strings", "\"a\" < \"b\"", "<", "type mismatch"},
		{"mod with strings", "\"a\" % \"b\"", "%", "type mismatch"},
		{"unary minus on bool", "-true", "-", "type mismatch"},
		{"unary not on number", "!5", "!", "type mismatch"},
		{"ternary condition not bool", "1 ? 1 : 0", "?", "condition must be boolean"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, nil)
			if err != nil {
				t.Fatalf("Compile() unexpected error = %v", err)
			}
			_, err = compiled.Eval(nil)
			if err == nil {
				t.Fatalf("expected error containing %q, got none", tt.errMsg)
			}
			var evalErr *EvalError
			if !errors.As(err, &evalErr) {
				t.Fatalf("expected EvalError, got %T: %v", evalErr, err)
			}
			if !strings.Contains(evalErr.Msg, tt.errMsg) {
				t.Errorf("error message = %q, want containing %q", evalErr.Msg, tt.errMsg)
			}
		})
	}
}

func TestNaNAndInf(t *testing.T) {
	// Test division resulting in Inf (division by very small number)
	tests := []struct {
		name   string
		source string
	}{
		{"division by zero", "1 / 0"},
		{"modulo by zero", "1 % 0"},
		{"very large result", "1e308 * 10"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, nil)
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			_, err = compiled.Eval(nil)
			if err == nil {
				t.Fatalf("expected NaN/Inf error for %s", tt.source)
			}
		})
	}
}

func TestParenthesesGrouping(t *testing.T) {
	tests := []struct {
		name        string
		source      string
		vars        map[string]Value
		want        float64
		wantErr     bool
		errContains string
	}{
		{"simple parens", "(5 + 3) * 2", nil, 16, false, ""},
		{"nested parens", "((5 + 3) * 2)", nil, 16, false, ""},
		{"parens change order", "5 + 3 * 2", nil, 11, false, ""},
		{"parens change order 2", "5 + (3 * 2)", nil, 11, false, ""},
		{"complex expression", "((1 + 2) * (3 + 4)) / 2", nil, 10.5, false, ""},
		{"parens with ternary", "(true && false) ? 1 : 0", nil, 0, false, ""},
		{"unclosed paren error", "5 + (3", nil, 0, true, "parse error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, nil)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error containing %q, got none", tt.errContains)
				}
				if !strings.Contains(err.Error(), tt.errContains) {
					t.Errorf("error = %v, want containing %q", err, tt.errContains)
				}
				return
			}
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(nil)
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			if got.Kind != KindNumber {
				t.Fatalf("expected number, got %s", got.Kind)
			}
			if math.Abs(got.Float-tt.want) > 1e-9 {
				t.Errorf("Eval() = %v, want %v", got.Float, tt.want)
			}
		})
	}
}

func TestCache(t *testing.T) {
	cache := NewCache()

	// Compile and cache an expression
	compiled, err := Compile("1 + 2", nil)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	// Store in cache
	cache.Set(compiled.Key(), VarSchema{}, compiled)

	// Verify size
	if size := cache.Size(); size != 1 {
		t.Errorf("cache.Size() = %d, want 1", size)
	}

	// Retrieve from cache
	retrieved, ok := cache.Get(compiled.Key(), VarSchema{})
	if !ok {
		t.Fatal("expected to find compiled expression in cache")
	}
	if retrieved != compiled {
		t.Error("expected same compiled expression from cache")
	}

	// Clear cache
	cache.InvalidateAll()
	if size := cache.Size(); size != 0 {
		t.Errorf("after InvalidateAll(), cache.Size() = %d, want 0", size)
	}
}

func TestCompiledExprKey(t *testing.T) {
	compiled, err := Compile("1 + 2", nil)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	if compiled.Key() == "" {
		t.Error("expected non-empty key")
	}
	if compiled.Source() != "1 + 2" {
		t.Errorf("Source() = %q, want %q", compiled.Source(), "1 + 2")
	}
}

func TestCompiledExprHashIsDeterministic(t *testing.T) {
	compiled1, err := Compile("x + y", VarSchema{"x": KindNumber, "y": KindNumber})
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	compiled2, err := Compile("x + y", VarSchema{"y": KindNumber, "x": KindNumber}) // Different order
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	// Hash should be the same because schema is sorted
	if compiled1.Key() != compiled2.Key() {
		t.Errorf("expected same key for same expression, got %q and %q", compiled1.Key(), compiled2.Key())
	}
}

// Helper functions are in expr.go (valuesEqual)

// FuzzCompile tests that parsing malformed input never panics.
func FuzzCompile(f *testing.F) {
	seeds := []string{
		"1 + 2",
		"x > 0",
		"true ? 1 : 0",
		"",
		"((((",
		"1/0",
		"undefined_var",
		"'unclosed string",
		strings.Repeat("(", 1000),
		strings.Repeat(")", 1000),
		strings.Repeat("a", 600),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > MaxSourceLength {
			t.Skip()
		}
		_, err := Compile(src, nil)
		// We don't care if it errors - the key is that it doesn't panic
		_ = err
	})
}

// TestCacheHitRate verifies 0 re-parses across 100 evaluations.
func TestCacheHitRate(t *testing.T) {
	source := "x * 2 + 1"
	schema := VarSchema{"x": KindNumber}
	cache := NewCache()

	// Compile and store in cache
	expr, err := Compile(source, schema)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	key := expr.Key()
	cache.Set(key, schema, expr)

	// 100 evaluations should hit cache (conceptually, the cache prevents recompilation)
	for i := 0; i < 100; i++ {
		cached, found := cache.Get(key, schema)
		if !found {
			t.Error("expected cache hit")
		}
		vars := map[string]Value{"x": {Kind: KindNumber, Float: float64(i)}}
		got, err := cached.Eval(vars)
		if err != nil {
			t.Fatalf("Eval failed: %v", err)
		}
		want := float64(i*2 + 1)
		if got.Float != want {
			t.Errorf("iteration %d: got %v, want %v", i, got.Float, want)
		}
	}

	hits, _ := cache.Stats()
	if hits < 100 {
		t.Errorf("expected at least 100 hits, got %d", hits)
	}
}

// TestProtocolExamples tests the expressions from PROTOCOL.md section 5.
func TestProtocolExamples(t *testing.T) {
	// Example 1: cpu_usage > warning_threshold ? '#ff3333' : '#33ff33'
	t.Run("protocol example 1", func(t *testing.T) {
		source := "cpu_usage > warning_threshold ? '#ff3333' : '#33ff33'"
		schema := VarSchema{
			"cpu_usage":         KindNumber,
			"warning_threshold": KindNumber,
		}

		// Test when cpu_usage > threshold
		compiled, err := Compile(source, schema)
		if err != nil {
			t.Fatalf("Compile failed: %v", err)
		}

		// Test when cpu_usage > threshold
		vars := map[string]Value{
			"cpu_usage":         {Kind: KindNumber, Float: 85},
			"warning_threshold": {Kind: KindNumber, Float: 80},
		}
		got, err := compiled.Eval(vars)
		if err != nil {
			t.Fatalf("Eval failed: %v", err)
		}
		if got.Kind != KindString {
			t.Fatalf("expected string, got %v", got.Kind)
		}
		if got.String != "#ff3333" {
			t.Errorf("got %q, want #ff3333", got.String)
		}

		// Test when cpu_usage <= threshold
		vars["cpu_usage"] = Value{Kind: KindNumber, Float: 75}
		got, err = compiled.Eval(vars)
		if err != nil {
			t.Fatalf("Eval failed: %v", err)
		}
		if got.String != "#33ff33" {
			t.Errorf("got %q, want #33ff33", got.String)
		}
	})

	// Example 2: clamp temperature between safe min/max
	t.Run("protocol example 2", func(t *testing.T) {
		source := "clamp(temperature, 0, 100)"
		schema := VarSchema{"temperature": KindNumber}

		compiled, err := Compile(source, schema)
		if err != nil {
			t.Fatalf("Compile failed: %v", err)
		}

		// Test clamping a high value
		vars := map[string]Value{
			"temperature": {Kind: KindNumber, Float: 150},
		}
		got, err := compiled.Eval(vars)
		if err != nil {
			t.Fatalf("Eval failed: %v", err)
		}
		if got.Kind != KindNumber {
			t.Fatalf("expected number, got %v", got.Kind)
		}
		if got.Float != 100 {
			t.Errorf("got %v, want 100", got.Float)
		}

		// Test clamping a low value
		vars["temperature"] = Value{Kind: KindNumber, Float: -50}
		got, err = compiled.Eval(vars)
		if err != nil {
			t.Fatalf("Eval failed: %v", err)
		}
		if got.Float != 0 {
			t.Errorf("got %v, want 0", got.Float)
		}

		// Test clamping a value within range
		vars["temperature"] = Value{Kind: KindNumber, Float: 50}
		got, err = compiled.Eval(vars)
		if err != nil {
			t.Fatalf("Eval failed: %v", err)
		}
		if got.Float != 50 {
			t.Errorf("got %v, want 50", got.Float)
		}
	})
}

// TestCacheInvalidateByWidget tests that Invalidate(widgetID) properly removes entries.
func TestCacheInvalidateByWidget(t *testing.T) {
	cache := NewCache()

	// Compile and store expressions for different widgets
	expr1, err := Compile("x + 1", VarSchema{"x": KindNumber})
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	key1 := "widget1:" + expr1.Key()
	cache.Set(key1, VarSchema{"x": KindNumber}, expr1)

	expr2, err := Compile("y * 2", VarSchema{"y": KindNumber})
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	key2 := "widget2:" + expr2.Key()
	cache.Set(key2, VarSchema{"y": KindNumber}, expr2)

	// Verify both exist
	if _, ok := cache.Get(key1, VarSchema{"x": KindNumber}); !ok {
		t.Fatal("expected widget1 entry to exist")
	}
	if _, ok := cache.Get(key2, VarSchema{"y": KindNumber}); !ok {
		t.Fatal("expected widget2 entry to exist")
	}

	// Invalidate widget1
	cache.Invalidate("widget1")

	// Verify widget1 is gone, widget2 still exists
	if _, ok := cache.Get(key1, VarSchema{"x": KindNumber}); ok {
		t.Error("expected widget1 entry to be invalidated")
	}
	if _, ok := cache.Get(key2, VarSchema{"y": KindNumber}); !ok {
		t.Error("expected widget2 entry to still exist")
	}
}

func TestNowBuiltIn(t *testing.T) {
	tests := []struct {
		name        string
		source      string
		schema      VarSchema
		wantErr     bool
		wantKind    ValueKind // expected result kind
		checkNumber bool      // if true, verify positive number
	}{
		{"now()", "now()", nil, false, KindNumber, true},
		{"now in expression", "now() + 1000", nil, false, KindNumber, true},
		{"now in comparison", "now() > 0", nil, false, KindBool, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, tt.schema)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got none")
				}
				return
			}
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(nil)
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			if got.Kind != tt.wantKind {
				t.Errorf("expected %s kind, got %v", tt.wantKind, got.Kind)
			}
			if tt.checkNumber {
				if got.Kind != KindNumber {
					t.Errorf("expected number kind, got %v", got.Kind)
				} else if got.Float <= 0 {
					t.Errorf("expected positive timestamp, got %v", got.Float)
				}
			}
		})
	}
}

func TestAgeBuiltIn(t *testing.T) {
	tests := []struct {
		name      string
		source    string
		schema    VarSchema
		vars      map[string]Value
		wantMinMs float64 // minimum expected age in milliseconds
		wantMaxMs float64 // maximum expected age in milliseconds
	}{
		{
			name:      "age() with recent timestamp",
			source:    "age(timestamp)",
			schema:    VarSchema{"timestamp": KindNumber},
			vars:      map[string]Value{"timestamp": {Kind: KindNumber, Float: 0}},
			wantMinMs: 0,
			wantMaxMs: 1000 * 60 * 60 * 24 * 50, // ~50 days in ms
		},
		{
			name:      "age() with current timestamp",
			source:    "age(now())",
			schema:    nil,
			vars:      nil,
			wantMinMs: 0,
			wantMaxMs: 1000, // 1 second max
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, tt.schema)
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(tt.vars)
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			if got.Kind != KindNumber {
				t.Errorf("expected number kind, got %v", got.Kind)
			}
			if got.Float < tt.wantMinMs || got.Float > tt.wantMaxMs {
				t.Errorf("age = %v ms, want range [%v, %v]", got.Float, tt.wantMinMs, tt.wantMaxMs)
			}
		})
	}
}

func TestOperatorPrecedence(t *testing.T) {
	tests := []struct {
		name   string
		source string
		vars   map[string]Value
		want   float64
	}{
		// Multiplication before addition
		{"mul before add", "2 + 3 * 4", nil, 14},
		// Division before multiplication (left to right)
		{"div before mul left-to-right", "12 / 3 * 2", nil, 8},
		// Modulo same precedence as multiplication (left to right)
		{"mod with mul", "10 * 3 % 7", nil, 2},
		// Addition before subtraction (left to right)
		{"add before sub left-to-right", "10 - 3 + 2", nil, 9},
		// Comparison precedence over logical operators
		{"comparison over and", "5 > 3 && 2 < 10", nil, 1},
		{"comparison over or", "5 > 10 || 2 < 10", nil, 1},
		// Ternary has lowest precedence
		{"ternary after comparison", "true == true ? 1 : 0", nil, 1},
		// Complex precedence chain
		{"complex precedence", "2 + 3 * 4 > 10 && true", nil, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, nil)
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(tt.vars)
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			// For boolean results, convert to float
			expected := tt.want
			if got.Kind == KindBool {
				if (got.Bool && expected != 1) || (!got.Bool && expected != 0) {
					t.Errorf("Eval() = %v, want %v", got.Bool, expected != 0)
				}
				return
			}
			if got.Kind != KindNumber {
				t.Fatalf("expected number, got %s", got.Kind)
			}
			if math.Abs(got.Float-expected) > 1e-9 {
				t.Errorf("Eval() = %v, want %v", got.Float, expected)
			}
		})
	}
}

func TestLogicalShortCircuit(t *testing.T) {
	tests := []struct {
		name   string
		source string
		vars   map[string]Value
		want   bool
	}{
		// && short-circuit: false && <not evaluated>
		{"and short-circuit false left", "false && (1/0)", nil, false},

		// && short-circuit: true && <evaluated>
		{"and evaluate right", "true && false", nil, false},

		// || short-circuit: true || <not evaluated>
		{"or short-circuit true left", "true || (1/0)", nil, true},

		// || short-circuit: false || <evaluated>
		{"or evaluate right", "false || true", nil, true},

		// Chained short-circuit
		{"chained and short-circuit", "false && true && (1/0)", nil, false},
		{"chained or short-circuit", "true || false || (1/0)", nil, true},

		// Mixed precedence
		{"mixed precedence", "true || false && false", nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := Compile(tt.source, nil)
			if err != nil {
				t.Fatalf("Compile() error = %v", err)
			}
			got, err := compiled.Eval(tt.vars)
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			if got.Kind != KindBool {
				t.Fatalf("expected bool, got %s", got.Kind)
			}
			if got.Bool != tt.want {
				t.Errorf("Eval() = %v, want %v", got.Bool, tt.want)
			}
		})
	}
}

func TestProtocolRoundConcatenation(t *testing.T) {
	// From PROTOCOL.md line 262: 'CPU: ' + round(cpu_usage) + '%'
	source := "'CPU: ' + round(cpu_usage) + '%'"
	schema := VarSchema{"cpu_usage": KindNumber}
	compiled, err := Compile(source, schema)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	tests := []struct {
		name string
		vars map[string]Value
		want string
	}{
		{"cpu_usage 75.5", map[string]Value{"cpu_usage": {Kind: KindNumber, Float: 75.5}}, "CPU: 76%"},
		{"cpu_usage 39.2", map[string]Value{"cpu_usage": {Kind: KindNumber, Float: 39.2}}, "CPU: 39%"},
		{"cpu_usage 0", map[string]Value{"cpu_usage": {Kind: KindNumber, Float: 0}}, "CPU: 0%"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := compiled.Eval(tt.vars)
			if err != nil {
				t.Fatalf("Eval() error = %v", err)
			}
			if got.Kind != KindString {
				t.Fatalf("expected string, got %s", got.Kind)
			}
			if got.String != tt.want {
				t.Errorf("Eval() = %q, want %q", got.String, tt.want)
			}
		})
	}
}

func TestHostileCorpus(t *testing.T) {
	// Hostile corpus: malformed, deeply nested, extreme inputs
	tests := []struct {
		name        string
		source      string
		wantErr     bool
		errContains string
	}{
		// Empty/whitespace
		{"empty", "", true, ""},

		// Malformed expressions
		{"unclosed paren", "((1 + 2)", true, "parse error"},
		{"unclosed bracket", "[1, 2, 3]", true, "parse error"},
		{"unclosed string double", "\"hello", true, "string literal"},
		{"unclosed string single", "'hello", true, "string literal"},
		{"unclosed quote in string", `"hello "world"`, true, "trailing garbage"},
		{"invalid operator", "1 %%% 2", true, "parse error"},
		{"missing operand", "1 + ", true, "parse error"},
		{"standalone operator", "*", true, "parse error"},
		{"double unary", "--5", false, ""}, // -(-5) = 5, valid syntax

		// Deeply nested (at limit)
		{"deeply nested at limit", strings.Repeat("(", 31) + "1" + strings.Repeat(")", 31), false, ""},
		{"deeply nested over limit", strings.Repeat("(", 32) + "1" + strings.Repeat(")", 32), true, "depth"},

		// Very long source (at limit)
		{"long source at limit", strings.Repeat("a", 512), false, ""},
		{"long source over limit", strings.Repeat("a", 513), true, "too long"},

		// Extreme tokens
		{"very long number", "1" + strings.Repeat("0", 200), false, ""},
		{"unicode in expression", "x + 日本語", false, ""},
		{"null bytes", "test\x00var", true, "trailing garbage"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Compile(tt.source, nil)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error containing %q, got none", tt.errContains)
				}
				if tt.errContains != "" && !strings.Contains(err.Error(), tt.errContains) {
					t.Errorf("error = %q, want containing %q", err.Error(), tt.errContains)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestFuzzCompileCorpus(t *testing.T) {
	// Corpus of inputs to test
	corpus := []string{
		// From FuzzCompile seeds
		"1 + 2",
		"x > 0",
		"true ? 1 : 0",
		"",
		"((((",
		"1/0",
		"undefined_var",
		"'unclosed string",

		// Additional hostile inputs
		"((((((((((((((((((((((((((((((((((((((((",                                         // deep nesting
		"12345678901234567890123456789012345678901234567890123456789012345678901234567890", // long number
		"\x00\x01\x02", // null bytes
		"(((", ")))",   // unbalanced parens
		"1 + 2 + 3 + 4 + 5 + 6 + 7 + 8 + 9 + 10", // long expression
		"true && false || true && false || true", // complex logical
		"1 + 2 * 3 - 4 / 5 % 6",                  // mixed operators
		"now()",                                  // built-in
		"age(1234567890)",                        // built-in with arg
		"round(3.5)",                             // built-in with arg
		"contains('hello', 'll')",                // built-in string
		"clamp(5, 0, 10)",                        // built-in with multiple args
		"min(1, 2) + max(3, 4)",                  // multiple built-ins
	}

	for _, input := range corpus {
		t.Run("corpus_"+strings.ReplaceAll(input, " ", "_"), func(t *testing.T) {
			// Should never panic
			_, err := Compile(input, nil)
			_ = err
		})
	}
}
