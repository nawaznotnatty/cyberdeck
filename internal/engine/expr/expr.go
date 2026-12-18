package expr

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxSourceLength is the maximum allowed source expression length.
const MaxSourceLength = 512

// MaxASTDepth is the maximum allowed AST nesting depth.
const MaxASTDepth = 32

// ValueKind represents the type of a value in the expression language.
type ValueKind int

const (
	KindNumber ValueKind = iota
	KindBool
	KindString
	KindInvalid
)

// String returns the full name representation of the ValueKind.
func (k ValueKind) String() string {
	switch k {
	case KindNumber:
		return "number"
	case KindBool:
		return "bool"
	case KindString:
		return "string"
	default:
		return "unknown"
	}
}

// Value represents a value in the expression language.
type Value struct {
	Kind   ValueKind
	Float  float64
	Bool   bool
	String string
}

// VarSchema defines the expected types for variables at compile time.
type VarSchema map[string]ValueKind

// CompiledExpr is a compiled expression ready for evaluation.
type CompiledExpr struct {
	source string
	ast    node
	schema VarSchema
	hash   string
}

// node is the AST node interface.
type node interface {
	node()
	eval(vars map[string]Value) (Value, error)
}

// exprNode is the base node type with depth tracking.
type exprNode struct {
	depth int
}

// Number node represents a numeric literal.
type NumberNode struct {
	exprNode
	Value float64
}

func (n *NumberNode) node() {}

func (n *NumberNode) eval(vars map[string]Value) (Value, error) {
	return Value{Kind: KindNumber, Float: n.Value}, nil
}

// StringNode represents a string literal.
type StringNode struct {
	exprNode
	Value string
}

func (n *StringNode) node() {}

func (n *StringNode) eval(vars map[string]Value) (Value, error) {
	return Value{Kind: KindString, String: n.Value}, nil
}

// BoolNode represents a boolean literal.
type BoolNode struct {
	exprNode
	Value bool
}

func (n *BoolNode) node() {}

func (n *BoolNode) eval(vars map[string]Value) (Value, error) {
	return Value{Kind: KindBool, Bool: n.Value}, nil
}

// VarNode represents a variable reference.
type VarNode struct {
	exprNode
	Name string
}

func (n *VarNode) node() {}

func (n *VarNode) eval(vars map[string]Value) (Value, error) {
	v, ok := vars[n.Name]
	if !ok {
		return Value{}, &EvalError{Msg: fmt.Sprintf("undefined variable %q", n.Name)}
	}
	return v, nil
}

// BinaryOpNode represents a binary operation.
type BinaryOpNode struct {
	exprNode
	Op          string
	Left, Right node
}

func (n *BinaryOpNode) node() {}

func (n *BinaryOpNode) eval(vars map[string]Value) (Value, error) {
	left, err := n.Left.eval(vars)
	if err != nil {
		return Value{}, err
	}

	// Short-circuit evaluation for && and ||
	// Right operand is NOT evaluated if left determines the result
	switch n.Op {
	case "&&":
		if !left.KindIsBool() {
			return Value{}, &EvalError{Msg: fmt.Sprintf("type mismatch in &&: left operand must be boolean")}
		}
		// Short-circuit: if left is false, return false without evaluating right
		if !left.Bool {
			return Value{Kind: KindBool, Bool: false}, nil
		}
		// Left is true, now evaluate right
		right, err := n.Right.eval(vars)
		if err != nil {
			return Value{}, err
		}
		if !right.KindIsBool() {
			return Value{}, &EvalError{Msg: fmt.Sprintf("type mismatch in &&: right operand must be boolean")}
		}
		return Value{Kind: KindBool, Bool: right.Bool}, nil
	case "||":
		if !left.KindIsBool() {
			return Value{}, &EvalError{Msg: fmt.Sprintf("type mismatch in ||: left operand must be boolean")}
		}
		// Short-circuit: if left is true, return true without evaluating right
		if left.Bool {
			return Value{Kind: KindBool, Bool: true}, nil
		}
		// Left is false, now evaluate right
		right, err := n.Right.eval(vars)
		if err != nil {
			return Value{}, err
		}
		if !right.KindIsBool() {
			return Value{}, &EvalError{Msg: fmt.Sprintf("type mismatch in ||: right operand must be boolean")}
		}
		return Value{Kind: KindBool, Bool: right.Bool}, nil
	}

	// For all other operators, evaluate right operand normally
	right, err := n.Right.eval(vars)
	if err != nil {
		return Value{}, err
	}

	switch n.Op {
	case "+":
		switch left.Kind {
		case KindNumber, KindBool:
			if right.Kind != KindNumber && right.Kind != KindBool {
				return Value{}, &EvalError{Msg: fmt.Sprintf("type mismatch in +: cannot add %s and %s", kindName(left.Kind), kindName(right.Kind))}
			}
			return Value{Kind: KindNumber, Float: toFloat(left) + toFloat(right)}, nil
		case KindString:
			if right.Kind != KindString && right.Kind != KindNumber && right.Kind != KindBool {
				return Value{}, &EvalError{Msg: fmt.Sprintf("type mismatch in +: cannot concatenate string with %s", kindName(right.Kind))}
			}
			// String concatenation with implicit number/bool conversion
			rightStr := right.String
			if right.Kind == KindNumber {
				rightStr = strconv.FormatFloat(right.Float, 'f', -1, 64)
			} else if right.Kind == KindBool {
				if right.Bool {
					rightStr = "1"
				} else {
					rightStr = "0"
				}
			}
			return Value{Kind: KindString, String: left.String + rightStr}, nil
		default:
			return Value{}, &EvalError{Msg: "type mismatch in +: operand must be number, bool, or string"}
		}
	case "-":
		if left.Kind != KindNumber || right.Kind != KindNumber {
			return Value{}, &EvalError{Msg: "type mismatch in -: operands must be numbers"}
		}
		result := left.Float - right.Float
		if math.IsNaN(result) || math.IsInf(result, 0) {
			return Value{}, &EvalError{Msg: fmt.Sprintf("invalid result: %v", result)}
		}
		return Value{Kind: KindNumber, Float: result}, nil
	case "*":
		if left.Kind != KindNumber || right.Kind != KindNumber {
			return Value{}, &EvalError{Msg: "type mismatch in *: operands must be numbers"}
		}
		result := left.Float * right.Float
		if math.IsNaN(result) || math.IsInf(result, 0) {
			return Value{}, &EvalError{Msg: fmt.Sprintf("invalid result: %v", result)}
		}
		return Value{Kind: KindNumber, Float: result}, nil
	case "/":
		if left.Kind != KindNumber || right.Kind != KindNumber {
			return Value{}, &EvalError{Msg: "type mismatch in /: operands must be numbers"}
		}
		if right.Float == 0 {
			return Value{}, &EvalError{Msg: "divide by zero"}
		}
		result := left.Float / right.Float
		if math.IsNaN(result) || math.IsInf(result, 0) {
			return Value{}, &EvalError{Msg: fmt.Sprintf("invalid result: %v", result)}
		}
		return Value{Kind: KindNumber, Float: result}, nil
	case "%":
		if left.Kind != KindNumber || right.Kind != KindNumber {
			return Value{}, &EvalError{Msg: "type mismatch in %: operands must be numbers"}
		}
		if right.Float == 0 {
			return Value{}, &EvalError{Msg: "divide by zero"}
		}
		return Value{Kind: KindNumber, Float: math.Mod(left.Float, right.Float)}, nil
	case "==":
		return Value{Kind: KindBool, Bool: valuesEqual(left, right)}, nil
	case "!=":
		return Value{Kind: KindBool, Bool: !valuesEqual(left, right)}, nil
	case "<":
		if left.Kind != KindNumber || right.Kind != KindNumber {
			return Value{}, &EvalError{Msg: "type mismatch in <: operands must be numbers"}
		}
		return Value{Kind: KindBool, Bool: left.Float < right.Float}, nil
	case "<=":
		if left.Kind != KindNumber || right.Kind != KindNumber {
			return Value{}, &EvalError{Msg: "type mismatch in <=: operands must be numbers"}
		}
		return Value{Kind: KindBool, Bool: left.Float <= right.Float}, nil
	case ">":
		if left.Kind != KindNumber || right.Kind != KindNumber {
			return Value{}, &EvalError{Msg: "type mismatch in >: operands must be numbers"}
		}
		return Value{Kind: KindBool, Bool: left.Float > right.Float}, nil
	case ">=":
		if left.Kind != KindNumber || right.Kind != KindNumber {
			return Value{}, &EvalError{Msg: "type mismatch in >=: operands must be numbers"}
		}
		return Value{Kind: KindBool, Bool: left.Float >= right.Float}, nil
	default:
		return Value{}, &EvalError{Msg: fmt.Sprintf("unknown operator %q", n.Op)}
	}
}

// UnaryOpNode represents a unary operation.
type UnaryOpNode struct {
	exprNode
	Op  string
	Arg node
}

func (n *UnaryOpNode) node() {}

func (n *UnaryOpNode) eval(vars map[string]Value) (Value, error) {
	arg, err := n.Arg.eval(vars)
	if err != nil {
		return Value{}, err
	}

	switch n.Op {
	case "-":
		if arg.Kind != KindNumber {
			return Value{}, &EvalError{Msg: "type mismatch in -: operand must be number"}
		}
		result := -arg.Float
		if math.IsNaN(result) || math.IsInf(result, 0) {
			return Value{}, &EvalError{Msg: fmt.Sprintf("invalid result: %v", result)}
		}
		return Value{Kind: KindNumber, Float: result}, nil
	case "!":
		if arg.Kind != KindBool {
			return Value{}, &EvalError{Msg: "type mismatch in !: operand must be boolean"}
		}
		return Value{Kind: KindBool, Bool: !arg.Bool}, nil
	default:
		return Value{}, &EvalError{Msg: fmt.Sprintf("unknown unary operator %q", n.Op)}
	}
}

// TernaryNode represents a ternary conditional expression.
type TernaryNode struct {
	exprNode
	Cond, Then, Else node
}

func (n *TernaryNode) node() {}

func (n *TernaryNode) eval(vars map[string]Value) (Value, error) {
	cond, err := n.Cond.eval(vars)
	if err != nil {
		return Value{}, err
	}
	if cond.Kind != KindBool {
		return Value{}, &EvalError{Msg: "ternary condition must be boolean"}
	}
	if cond.Bool {
		return n.Then.eval(vars)
	}
	return n.Else.eval(vars)
}

// FuncCallNode represents a function call.
type FuncCallNode struct {
	exprNode
	Name string
	Args []node
}

func (n *FuncCallNode) node() {}

func (n *FuncCallNode) eval(vars map[string]Value) (Value, error) {
	evalArgs := make([]Value, len(n.Args))
	for i, arg := range n.Args {
		v, err := arg.eval(vars)
		if err != nil {
			return Value{}, err
		}
		evalArgs[i] = v
	}

	switch n.Name {
	case "min":
		if len(evalArgs) != 2 {
			return Value{}, &EvalError{Msg: "min requires exactly 2 arguments"}
		}
		for _, a := range evalArgs {
			if a.Kind != KindNumber {
				return Value{}, &EvalError{Msg: "min requires numeric arguments"}
			}
		}
		return Value{Kind: KindNumber, Float: math.Min(evalArgs[0].Float, evalArgs[1].Float)}, nil
	case "max":
		if len(evalArgs) != 2 {
			return Value{}, &EvalError{Msg: "max requires exactly 2 arguments"}
		}
		for _, a := range evalArgs {
			if a.Kind != KindNumber {
				return Value{}, &EvalError{Msg: "max requires numeric arguments"}
			}
		}
		return Value{Kind: KindNumber, Float: math.Max(evalArgs[0].Float, evalArgs[1].Float)}, nil
	case "clamp":
		if len(evalArgs) != 3 {
			return Value{}, &EvalError{Msg: "clamp requires exactly 3 arguments"}
		}
		for _, a := range evalArgs {
			if a.Kind != KindNumber {
				return Value{}, &EvalError{Msg: "clamp requires numeric arguments"}
			}
		}
		// clamp(value, min, max) = min(max(value, min), max)
		result := math.Min(math.Max(evalArgs[0].Float, evalArgs[1].Float), evalArgs[2].Float)
		return Value{Kind: KindNumber, Float: result}, nil
	case "round":
		if len(evalArgs) != 1 {
			return Value{}, &EvalError{Msg: "round requires exactly 1 argument"}
		}
		if evalArgs[0].Kind != KindNumber {
			return Value{}, &EvalError{Msg: "round requires numeric argument"}
		}
		return Value{Kind: KindNumber, Float: math.Round(evalArgs[0].Float)}, nil
	case "now":
		if len(evalArgs) != 0 {
			return Value{}, &EvalError{Msg: "now requires exactly 0 arguments"}
		}
		now := float64(time.Now().UnixMilli())
		return Value{Kind: KindNumber, Float: now}, nil
	case "age":
		if len(evalArgs) != 1 {
			return Value{}, &EvalError{Msg: "age requires exactly 1 argument (timestamp in ms)"}
		}
		if evalArgs[0].Kind != KindNumber {
			return Value{}, &EvalError{Msg: "age requires numeric argument"}
		}
		ageMs := float64(time.Now().UnixMilli()) - evalArgs[0].Float
		return Value{Kind: KindNumber, Float: ageMs / 1000}, nil
	case "contains":
		if len(evalArgs) != 2 {
			return Value{}, &EvalError{Msg: "contains requires exactly 2 arguments"}
		}
		if evalArgs[0].Kind != KindString || evalArgs[1].Kind != KindString {
			return Value{}, &EvalError{Msg: "contains requires string arguments"}
		}
		return Value{Kind: KindBool, Bool: strings.Contains(evalArgs[0].String, evalArgs[1].String)}, nil
	default:
		return Value{}, &EvalError{Msg: fmt.Sprintf("unknown function %q", n.Name)}
	}
}

// ErrParse represents a parsing error.
type ErrParse struct {
	Msg  string
	Pos  int
	Line int
	Col  int
}

func (e *ErrParse) Error() string {
	return fmt.Sprintf("expr: parse error at %d:%d: %s", e.Line, e.Col, e.Msg)
}

// ErrCompile represents a compilation error.
type ErrCompile struct {
	Msg string
}

func (e *ErrCompile) Error() string {
	return "expr: " + e.Msg
}

// EvalError represents a runtime evaluation error.
type EvalError struct {
	Msg string
}

func (e *EvalError) Error() string {
	return "expr: " + e.Msg
}

// Compile compiles a source expression string with the given variable schema.
func Compile(source string, schema VarSchema) (*CompiledExpr, error) {
	if len(source) > MaxSourceLength {
		return nil, &ErrCompile{Msg: fmt.Sprintf("source too long: %d bytes, max %d", len(source), MaxSourceLength)}
	}

	p := &parser{src: source, pos: 0, schema: schema}
	ast, err := p.parseExpression(0)
	if err != nil {
		return nil, err
	}

	// Ensure entire source was consumed (except trailing whitespace)
	for p.pos < len(p.src) && unicode.IsSpace(rune(p.src[p.pos])) {
		p.pos++
	}
	if p.pos < len(p.src) {
		return nil, &ErrParse{Msg: "trailing garbage after expression", Pos: p.pos}
	}

	// Validate that all variables are declared
	if err := validateVars(ast, schema); err != nil {
		return nil, err
	}

	hash := sha256.Sum256([]byte(source))
	key := hex.EncodeToString(hash[:])

	return &CompiledExpr{
		source: source,
		ast:    ast,
		schema: schema,
		hash:   key,
	}, nil
}

// Eval evaluates the compiled expression with the given runtime variables.
func (ce *CompiledExpr) Eval(vars map[string]Value) (Value, error) {
	return ce.ast.eval(vars)
}

// Key returns the cache key for this compiled expression.
func (ce *CompiledExpr) Key() string {
	return ce.hash
}

// Source returns the original source string.
func (ce *CompiledExpr) Source() string {
	return ce.source
}

// parse is a Pratt parser for the expression language.
type parser struct {
	src    string
	pos    int
	schema VarSchema
	depth  int
}

// precedence returns the precedence level for a binary operator.
func precedence(op string) int {
	switch op {
	case "||":
		return 1
	case "&&":
		return 2
	case "==", "!=":
		return 3
	case "<", "<=", ">", ">=":
		return 4
	case "+", "-":
		return 5
	case "*", "/", "%":
		return 6
	case "?":
		return 0
	}
	return -1
}

// unaryPrecedence returns the precedence for unary operators (! and -).
const unaryPrecedence = 7

// isBinaryOp returns true if the token is a binary operator.
func isBinaryOp(tok string) bool {
	switch tok {
	case "+", "-", "*", "/", "%", "==", "!=", "<", "<=", ">", ">=", "&&", "||":
		return true
	default:
		return false
	}
}

// isUnaryOp returns true if the operator can be unary prefix.
func isUnaryOp(tok string) bool {
	return tok == "-" || tok == "!"
}

// parseExpression parses an expression with the given minimum precedence.
func (p *parser) parseExpression(minPrec int) (node, error) {
	if p.depth >= MaxASTDepth {
		return nil, &ErrParse{Msg: "expression exceeds max depth", Pos: p.pos}
	}
	p.depth++
	defer func() { p.depth-- }()

	left, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}

	for {
		peek := p.peekToken()
		if !isBinaryOp(peek) && peek != "?" {
			break
		}

		op := p.peekToken()
		prec := precedence(op)
		if prec < minPrec {
			break
		}

		p.consumeToken()

		if op == "?" {
			return p.parseTernary(left)
		}

		right, err := p.parseExpression(prec + 1)
		if err != nil {
			return nil, err
		}

		left = &BinaryOpNode{Op: op, Left: left, Right: right}
	}

	return left, nil
}

// parseTernary parses a ternary expression: cond ? then : else
func (p *parser) parseTernary(cond node) (node, error) {
	// The '?' was already consumed by parseExpression

	then, err := p.parseExpression(0)
	if err != nil {
		return nil, err
	}

	if err := p.expect(':'); err != nil {
		return nil, err
	}

	elseNode, err := p.parseExpression(0)
	if err != nil {
		return nil, err
	}

	return &TernaryNode{Cond: cond, Then: then, Else: elseNode}, nil
}

// parsePrimary parses primary expressions: literals, variables, function calls, grouping
func (p *parser) parsePrimary() (node, error) {
	// Skip leading whitespace
	for p.pos < len(p.src) && unicode.IsSpace(rune(p.src[p.pos])) {
		p.pos++
	}

	if p.pos >= len(p.src) {
		return nil, &ErrParse{Msg: "unexpected end of input", Pos: p.pos}
	}

	r, size := utf8.DecodeRuneInString(p.src[p.pos:])
	if size == 0 {
		return nil, &ErrParse{Msg: "unexpected end of input", Pos: p.pos}
	}

	// Handle unary operators
	if r == '-' || r == '!' {
		op := string(r)
		p.pos += size
		arg, err := p.parseExpression(unaryPrecedence + 1)
		if err != nil {
			return nil, err
		}
		return &UnaryOpNode{Op: op, Arg: arg}, nil
	}

	// Handle string literals (single or double quoted)
	if r == '"' || r == '\'' {
		return p.parseStringLiteral()
	}

	// Handle number literals
	if unicode.IsDigit(r) || r == '.' || (r == '-' && p.pos+1 < len(p.src) && (unicode.IsDigit(rune(p.src[p.pos+1])) || p.src[p.pos+1] == '.')) {
		return p.parseNumber()
	}

	// Handle grouping
	if r == '(' {
		p.pos += size
		inner, err := p.parseExpression(0)
		if err != nil {
			return nil, err
		}
		if err := p.expect(')'); err != nil {
			return nil, err
		}
		return inner, nil
	}

	// Handle identifiers (variables, boolean literals, or function calls)
	if unicode.IsLetter(r) || r == '_' {
		return p.parseIdentifierOrFunc()
	}

	return nil, &ErrParse{Msg: fmt.Sprintf("unexpected character %q", r), Pos: p.pos}
}

// parseStringLiteral parses a string literal.
func (p *parser) parseStringLiteral() (node, error) {
	quote := p.src[p.pos]
	p.pos++

	var sb strings.Builder
	for p.pos < len(p.src) {
		r, size := utf8.DecodeRuneInString(p.src[p.pos:])
		if r == rune(quote) {
			p.pos += size
			return &StringNode{Value: sb.String()}, nil
		}
		if r == '\\' {
			p.pos += size
			if p.pos >= len(p.src) {
				return nil, &ErrParse{Msg: "unterminated escape sequence", Pos: p.pos}
			}
			r2, _ := utf8.DecodeRuneInString(p.src[p.pos:])
			switch r2 {
			case 'n':
				sb.WriteRune('\n')
			case 't':
				sb.WriteRune('\t')
			case 'r':
				sb.WriteRune('\r')
			case '\\', '"', '\'':
				sb.WriteRune(r2)
			default:
				sb.WriteRune(r2)
			}
		} else {
			sb.WriteRune(r)
		}
		p.pos += size
	}
	return nil, &ErrParse{Msg: "unterminated string literal", Pos: p.pos}
}

// parseNumber parses a numeric literal.
func (p *parser) parseNumber() (node, error) {
	start := p.pos

	// Handle negative sign if present at the start (unary minus for negative numbers)
	if p.pos < len(p.src) && p.src[p.pos] == '-' {
		p.pos++
	}

	lastWasExponent := false
	for p.pos < len(p.src) {
		r, _ := utf8.DecodeRuneInString(p.src[p.pos:])
		if unicode.IsDigit(r) || r == '.' {
			lastWasExponent = false
			p.pos++
			continue
		}
		// Handle exponent notation: e or E starts exponent mode
		if r == 'e' || r == 'E' {
			lastWasExponent = true
			p.pos++
			continue
		}
		// Handle + or - only immediately after e or E (exponent sign)
		if lastWasExponent && (r == '+' || r == '-') {
			lastWasExponent = false
			p.pos++
			continue
		}
		break
	}

	numStr := p.src[start:p.pos]
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return nil, &ErrParse{Msg: fmt.Sprintf("invalid number %q", numStr), Pos: start}
	}

	return &NumberNode{Value: val}, nil
}

// parseIdentifierOrFunc parses a variable name or function call.
func (p *parser) parseIdentifierOrFunc() (node, error) {
	start := p.pos

	for p.pos < len(p.src) {
		r, size := utf8.DecodeRuneInString(p.src[p.pos:])
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.' {
			break
		}
		p.pos += size
	}

	name := p.src[start:p.pos]
	peek := p.peekToken()

	// Handle boolean literals
	if name == "true" {
		return &BoolNode{Value: true}, nil
	}
	if name == "false" {
		return &BoolNode{Value: false}, nil
	}

	if peek == "(" {
		// Function call
		p.consumeToken() // consume (

		var args []node
		if p.peekToken() != ")" {
			args = make([]node, 0)
			for {
				arg, err := p.parseExpression(0)
				if err != nil {
					return nil, err
				}
				args = append(args, arg)

				if p.peekToken() == "," {
					p.consumeToken()
				} else {
					break
				}
			}
		}

		if err := p.expect(')'); err != nil {
			return nil, err
		}

		return &FuncCallNode{Name: name, Args: args}, nil
	}

	// Variable reference
	return &VarNode{Name: name}, nil
}

// peekToken looks at the next token without consuming it.
func (p *parser) peekToken() string {
	peekPos := p.pos
	if peekPos >= len(p.src) {
		return ""
	}

	// Skip whitespace
	for peekPos < len(p.src) && unicode.IsSpace(rune(p.src[peekPos])) {
		peekPos++
	}
	if peekPos >= len(p.src) {
		return ""
	}

	r, size := utf8.DecodeRuneInString(p.src[peekPos:])

	// Check for two-character operators
	if r == '=' && peekPos+size < len(p.src) && p.src[peekPos+size] == '=' {
		return p.src[peekPos : peekPos+size+size]
	}
	if r == '!' && peekPos+size < len(p.src) && p.src[peekPos+size] == '=' {
		return p.src[peekPos : peekPos+size+size]
	}
	if r == '<' && peekPos+size < len(p.src) && p.src[peekPos+size] == '=' {
		return p.src[peekPos : peekPos+size+size]
	}
	if r == '>' && peekPos+size < len(p.src) && p.src[peekPos+size] == '=' {
		return p.src[peekPos : peekPos+size+size]
	}
	if r == '&' && peekPos+size < len(p.src) && p.src[peekPos+size] == '&' {
		return p.src[peekPos : peekPos+size+size]
	}
	if r == '|' && peekPos+size < len(p.src) && p.src[peekPos+size] == '|' {
		return p.src[peekPos : peekPos+size+size]
	}

	return string(r)
}

// consumeToken consumes the current token and returns it.
func (p *parser) consumeToken() string {
	peekPos := p.pos
	if peekPos >= len(p.src) {
		return ""
	}

	// Skip whitespace
	for peekPos < len(p.src) && unicode.IsSpace(rune(p.src[peekPos])) {
		peekPos++
	}

	r, size := utf8.DecodeRuneInString(p.src[peekPos:])

	// Check for two-character operators
	if r == '=' && peekPos+size < len(p.src) && p.src[peekPos+size] == '=' {
		p.pos = peekPos + size + size
		return p.src[peekPos : peekPos+size+size]
	}
	if r == '!' && peekPos+size < len(p.src) && p.src[peekPos+size] == '=' {
		p.pos = peekPos + size + size
		return p.src[peekPos : peekPos+size+size]
	}
	if r == '<' && peekPos+size < len(p.src) && p.src[peekPos+size] == '=' {
		p.pos = peekPos + size + size
		return p.src[peekPos : peekPos+size+size]
	}
	if r == '>' && peekPos+size < len(p.src) && p.src[peekPos+size] == '=' {
		p.pos = peekPos + size + size
		return p.src[peekPos : peekPos+size+size]
	}
	if r == '&' && peekPos+size < len(p.src) && p.src[peekPos+size] == '&' {
		p.pos = peekPos + size + size
		return p.src[peekPos : peekPos+size+size]
	}
	if r == '|' && peekPos+size < len(p.src) && p.src[peekPos+size] == '|' {
		p.pos = peekPos + size + size
		return p.src[peekPos : peekPos+size+size]
	}

	p.pos = peekPos + size
	return string(r)
}

// expect consumes a specific character or returns an error.
func (p *parser) expect(c rune) error {
	// Skip leading whitespace first
	for p.pos < len(p.src) && unicode.IsSpace(rune(p.src[p.pos])) {
		p.pos++
	}

	peekPos := p.pos
	if peekPos >= len(p.src) {
		return &ErrParse{Msg: fmt.Sprintf("expected %q, got end of input", c), Pos: p.pos}
	}

	r, size := utf8.DecodeRuneInString(p.src[peekPos:])
	if r != c {
		return &ErrParse{Msg: fmt.Sprintf("expected %q, got %q", c, r), Pos: p.pos}
	}

	p.pos = peekPos + size
	return nil
}

// validateVars recursively validates that all variables are declared in the schema.
func validateVars(n node, schema VarSchema) error {
	switch node := n.(type) {
	case *VarNode:
		// If schema is nil, skip compile-time validation - variables will be
		// checked at runtime when Eval() is called.
		if schema != nil {
			if _, ok := schema[node.Name]; !ok {
				return &ErrCompile{Msg: fmt.Sprintf("undefined variable %q", node.Name)}
			}
		}
	case *BinaryOpNode:
		if err := validateVars(node.Left, schema); err != nil {
			return err
		}
		return validateVars(node.Right, schema)
	case *UnaryOpNode:
		return validateVars(node.Arg, schema)
	case *TernaryNode:
		if err := validateVars(node.Cond, schema); err != nil {
			return err
		}
		if err := validateVars(node.Then, schema); err != nil {
			return err
		}
		return validateVars(node.Else, schema)
	case *FuncCallNode:
		for _, arg := range node.Args {
			if err := validateVars(arg, schema); err != nil {
				return err
			}
		}
	case *NumberNode, *StringNode, *BoolNode:
		// Literals have no variables
	}
	return nil
}

// Helper functions

func kindName(k ValueKind) string {
	switch k {
	case KindNumber:
		return "number"
	case KindBool:
		return "bool"
	case KindString:
		return "string"
	default:
		return "unknown"
	}
}

func (v Value) KindIsBool() bool {
	return v.Kind == KindBool
}

func toFloat(v Value) float64 {
	switch v.Kind {
	case KindNumber:
		return v.Float
	case KindBool:
		if v.Bool {
			return 1
		}
		return 0
	case KindString:
		f, _ := strconv.ParseFloat(v.String, 64)
		return f
	default:
		return 0
	}
}

func valuesEqual(a, b Value) bool {
	switch a.Kind {
	case KindNumber:
		if b.Kind != KindNumber {
			return false
		}
		return a.Float == b.Float
	case KindBool:
		if b.Kind != KindBool {
			return false
		}
		return a.Bool == b.Bool
	case KindString:
		if b.Kind != KindString {
			return false
		}
		return a.String == b.String
	default:
		return false
	}
}
