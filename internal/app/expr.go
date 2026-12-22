package app

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	maxExprDepth = 32
	maxExprLen   = 512
)

type tokKind int

const (
	tokEOF tokKind = iota
	tokNum
	tokStr
	tokBool
	tokNull
	tokIdent
	tokPlus
	tokMinus
	tokStar
	tokSlash
	tokPercent
	tokEq
	tokNeq
	tokLt
	tokLte
	tokGt
	tokGte
	tokAnd
	tokOr
	tokBang
	tokQuestion
	tokColon
	tokLParen
	tokRParen
	tokComma
)

type token struct {
	kind tokKind
	val  string
	num  float64
	b    bool
}

func tokenize(src string) ([]token, error) {
	if len(src) > maxExprLen {
		return nil, fmt.Errorf("expression exceeds max length %d", maxExprLen)
	}
	var out []token
	i := 0
	for i < len(src) {
		ch := src[i]
		if unicode.IsSpace(rune(ch)) {
			i++
			continue
		}
		if ch >= '0' && ch <= '9' {
			start := i
			dot := false
			for i < len(src) && ((src[i] >= '0' && src[i] <= '9') || (src[i] == '.' && !dot)) {
				if src[i] == '.' {
					dot = true
				}
				i++
			}
			n, err := strconv.ParseFloat(src[start:i], 64)
			if err != nil {
				return nil, fmt.Errorf("invalid number %q", src[start:i])
			}
			out = append(out, token{kind: tokNum, num: n})
			continue
		}
		if ch == '\'' || ch == '"' {
			quote := ch
			i++
			var sb strings.Builder
			closed := false
			for i < len(src) {
				if src[i] == '\\' && i+1 < len(src) {
					i++
					switch src[i] {
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					case 'r':
						sb.WriteByte('\r')
					case '\\', '"', '\'':
						sb.WriteByte(src[i])
					default:
						sb.WriteByte(src[i])
					}
					i++
					continue
				}
				if src[i] == quote {
					closed = true
					i++
					break
				}
				sb.WriteByte(src[i])
				i++
			}
			if !closed {
				return nil, errors.New("unterminated string literal")
			}
			out = append(out, token{kind: tokStr, val: sb.String()})
			continue
		}
		if isIdentStart(ch) {
			start := i
			for i < len(src) && isIdentPart(src[i]) {
				i++
			}
			word := src[start:i]
			switch word {
			case "true":
				out = append(out, token{kind: tokBool, b: true})
			case "false":
				out = append(out, token{kind: tokBool, b: false})
			case "null":
				out = append(out, token{kind: tokNull})
			default:
				out = append(out, token{kind: tokIdent, val: word})
			}
			continue
		}
		if i+1 < len(src) {
			two := src[i : i+2]
			switch two {
			case "==":
				out = append(out, token{kind: tokEq})
				i += 2
				continue
			case "!=":
				out = append(out, token{kind: tokNeq})
				i += 2
				continue
			case "<=":
				out = append(out, token{kind: tokLte})
				i += 2
				continue
			case ">=":
				out = append(out, token{kind: tokGte})
				i += 2
				continue
			case "&&":
				out = append(out, token{kind: tokAnd})
				i += 2
				continue
			case "||":
				out = append(out, token{kind: tokOr})
				i += 2
				continue
			}
		}
		switch ch {
		case '+':
			out = append(out, token{kind: tokPlus})
		case '-':
			out = append(out, token{kind: tokMinus})
		case '*':
			out = append(out, token{kind: tokStar})
		case '/':
			out = append(out, token{kind: tokSlash})
		case '%':
			out = append(out, token{kind: tokPercent})
		case '<':
			out = append(out, token{kind: tokLt})
		case '>':
			out = append(out, token{kind: tokGt})
		case '!':
			out = append(out, token{kind: tokBang})
		case '?':
			out = append(out, token{kind: tokQuestion})
		case ':':
			out = append(out, token{kind: tokColon})
		case '(':
			out = append(out, token{kind: tokLParen})
		case ')':
			out = append(out, token{kind: tokRParen})
		case ',':
			out = append(out, token{kind: tokComma})
		default:
			return nil, fmt.Errorf("unexpected character %q at offset %d", ch, i)
		}
		i++
	}
	out = append(out, token{kind: tokEOF})
	return out, nil
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c == '.'
}

type parser struct {
	toks     []token
	pos      int
	depth    int
	skipEval bool
	env      func(name string) (any, error)
}

func (p *parser) peek() token {
	if p.pos >= len(p.toks) {
		return token{kind: tokEOF}
	}
	return p.toks[p.pos]
}

func (p *parser) next() token {
	t := p.peek()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return t
}

func (p *parser) enter() error {
	p.depth++
	if p.depth > maxExprDepth {
		return errors.New("expression nesting limit exceeded")
	}
	return nil
}

func (p *parser) leave() { p.depth-- }

// EvalExpression safely evaluates a deterministic expression with zero code/shell execution.
func EvalExpression(src string, lookup func(name string) (any, error)) (any, error) {
	if strings.TrimSpace(src) == "" {
		return nil, nil
	}
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	return evalTokens(toks, lookup)
}

func evalTokens(toks []token, lookup func(name string) (any, error)) (any, error) {
	p := &parser{toks: toks, env: lookup}
	val, err := p.parseTernary()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokEOF {
		return nil, fmt.Errorf("unexpected token %v", p.peek().val)
	}
	return val, nil
}

func (p *parser) parseTernary() (any, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	cond, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.peek().kind == tokQuestion {
		p.next()
		prevSkip := p.skipEval
		condTrue := !prevSkip && toBool(cond)
		p.skipEval = prevSkip || !condTrue
		thenVal, err := p.parseTernary()
		if err != nil {
			p.skipEval = prevSkip
			return nil, err
		}
		if p.next().kind != tokColon {
			p.skipEval = prevSkip
			return nil, errors.New("expected ':' in ternary expression")
		}
		p.skipEval = prevSkip || condTrue
		elseVal, err := p.parseTernary()
		p.skipEval = prevSkip
		if err != nil {
			return nil, err
		}
		if prevSkip {
			return nil, nil
		}
		if condTrue {
			return thenVal, nil
		}
		return elseVal, nil
	}
	return cond, nil
}

func (p *parser) parseOr() (any, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		p.next()
		prevSkip := p.skipEval
		shortCircuit := prevSkip || toBool(left)
		p.skipEval = shortCircuit
		right, err := p.parseAnd()
		p.skipEval = prevSkip
		if err != nil {
			return nil, err
		}
		if prevSkip {
			left = false
			continue
		}
		if shortCircuit {
			left = true
		} else {
			left = toBool(right)
		}
	}
	return left, nil
}

func (p *parser) parseAnd() (any, error) {
	left, err := p.parseEq()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		p.next()
		prevSkip := p.skipEval
		shortCircuit := prevSkip || !toBool(left)
		p.skipEval = shortCircuit
		right, err := p.parseEq()
		p.skipEval = prevSkip
		if err != nil {
			return nil, err
		}
		if prevSkip {
			left = false
			continue
		}
		if shortCircuit {
			left = false
		} else {
			left = toBool(right)
		}
	}
	return left, nil
}

func (p *parser) parseEq() (any, error) {
	left, err := p.parseRel()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokEq || p.peek().kind == tokNeq {
		op := p.next().kind
		right, err := p.parseRel()
		if err != nil {
			return nil, err
		}
		eq := valuesEqual(left, right)
		if op == tokNeq {
			eq = !eq
		}
		left = eq
	}
	return left, nil
}

func (p *parser) parseRel() (any, error) {
	left, err := p.parseAdd()
	if err != nil {
		return nil, err
	}
	for {
		k := p.peek().kind
		if k != tokLt && k != tokLte && k != tokGt && k != tokGte {
			break
		}
		p.next()
		right, err := p.parseAdd()
		if err != nil {
			return nil, err
		}
		ln, lok := toFloat(left)
		rn, rok := toFloat(right)
		if lok && rok {
			switch k {
			case tokLt:
				left = ln < rn
			case tokLte:
				left = ln <= rn
			case tokGt:
				left = ln > rn
			case tokGte:
				left = ln >= rn
			}
		} else {
			ls, rs := toString(left), toString(right)
			switch k {
			case tokLt:
				left = ls < rs
			case tokLte:
				left = ls <= rs
			case tokGt:
				left = ls > rs
			case tokGte:
				left = ls >= rs
			}
		}
	}
	return left, nil
}

func (p *parser) parseAdd() (any, error) {
	left, err := p.parseMul()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokPlus || p.peek().kind == tokMinus {
		op := p.next().kind
		right, err := p.parseMul()
		if err != nil {
			return nil, err
		}
		if op == tokPlus {
			if _, lok := left.(string); lok {
				left = toString(left) + toString(right)
				continue
			}
			if _, rok := right.(string); rok {
				left = toString(left) + toString(right)
				continue
			}
			ln, _ := toFloat(left)
			rn, _ := toFloat(right)
			left = ln + rn
		} else {
			ln, _ := toFloat(left)
			rn, _ := toFloat(right)
			left = ln - rn
		}
	}
	return left, nil
}

func (p *parser) parseMul() (any, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokStar || p.peek().kind == tokSlash || p.peek().kind == tokPercent {
		op := p.next().kind
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		ln, _ := toFloat(left)
		rn, _ := toFloat(right)
		switch op {
		case tokStar:
			left = ln * rn
		case tokSlash:
			if rn == 0 {
				left = 0.0
			} else {
				left = ln / rn
			}
		case tokPercent:
			if rn == 0 {
				left = 0.0
			} else {
				left = math.Mod(ln, rn)
			}
		}
	}
	return left, nil
}

func (p *parser) parseUnary() (any, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	switch p.peek().kind {
	case tokBang:
		p.next()
		v, err := p.parseUnary()
		return !toBool(v), err
	case tokMinus:
		p.next()
		v, err := p.parseUnary()
		f, _ := toFloat(v)
		return -f, err
	default:
		return p.parsePrimary()
	}
}

func (p *parser) parsePrimary() (any, error) {
	t := p.next()
	switch t.kind {
	case tokNum:
		return t.num, nil
	case tokStr:
		return t.val, nil
	case tokBool:
		return t.b, nil
	case tokNull:
		return nil, nil
	case tokLParen:
		v, err := p.parseTernary()
		if err != nil {
			return nil, err
		}
		if p.next().kind != tokRParen {
			return nil, errors.New("expected ')'")
		}
		return v, nil
	case tokIdent:
		if p.peek().kind == tokLParen {
			p.next()
			var args []any
			if p.peek().kind != tokRParen {
				for {
					a, err := p.parseTernary()
					if err != nil {
						return nil, err
					}
					args = append(args, a)
					if p.peek().kind == tokComma {
						p.next()
						continue
					}
					break
				}
			}
			if p.next().kind != tokRParen {
				return nil, fmt.Errorf("expected ')' after call to %s", t.val)
			}
			if p.skipEval {
				return nil, nil
			}
			return callBuiltin(t.val, args)
		}
		if p.skipEval {
			return nil, nil
		}
		if p.env != nil {
			return p.env(t.val)
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("unexpected token %q", t.val)
	}
}

func callBuiltin(name string, args []any) (any, error) {
	switch name {
	case "round":
		if len(args) < 1 {
			return 0.0, nil
		}
		x, _ := toFloat(args[0])
		prec := 0.0
		if len(args) > 1 {
			prec, _ = toFloat(args[1])
		}
		pow := math.Pow(10, math.Min(math.Max(prec, 0), 6))
		return math.Round(x*pow) / pow, nil
	case "min":
		if len(args) < 2 {
			return 0.0, nil
		}
		a, _ := toFloat(args[0])
		b, _ := toFloat(args[1])
		return math.Min(a, b), nil
	case "max":
		if len(args) < 2 {
			return 0.0, nil
		}
		a, _ := toFloat(args[0])
		b, _ := toFloat(args[1])
		return math.Max(a, b), nil
	case "clamp":
		if len(args) < 3 {
			return 0.0, nil
		}
		x, _ := toFloat(args[0])
		lo, _ := toFloat(args[1])
		hi, _ := toFloat(args[2])
		return math.Min(math.Max(x, lo), hi), nil
	case "abs":
		if len(args) < 1 {
			return 0.0, nil
		}
		x, _ := toFloat(args[0])
		return math.Abs(x), nil
	case "contains":
		if len(args) < 2 {
			return false, nil
		}
		return strings.Contains(toString(args[0]), toString(args[1])), nil
	case "upper":
		if len(args) < 1 {
			return "", nil
		}
		return strings.ToUpper(toString(args[0])), nil
	case "lower":
		if len(args) < 1 {
			return "", nil
		}
		return strings.ToLower(toString(args[0])), nil
	case "len":
		if len(args) < 1 {
			return 0.0, nil
		}
		return float64(len(toString(args[0]))), nil
	default:
		return nil, fmt.Errorf("unknown function %q", name)
	}
}

func toBool(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case int:
		return x != 0
	case string:
		return x != "" && x != "false" && x != "0"
	default:
		return true
	}
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func toString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return strconv.FormatFloat(x, 'f', -1, 64)
		}
		if x == math.Trunc(x) && x >= -9223372036854775808.0 && x < 9223372036854775808.0 {
			return strconv.FormatInt(int64(x), 10)
		}
		if math.Abs(x) >= 1e15 {
			return strconv.FormatFloat(x, 'g', -1, 64)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func valuesEqual(a, b any) bool {
	af, aok := toFloat(a)
	bf, bok := toFloat(b)
	if aok && bok {
		return af == bf
	}
	return toString(a) == toString(b)
}

// ExprRateLimiter enforces bounded evaluations per second per named expression and guards cycles.
type ExprRateLimiter struct {
	mu      sync.Mutex
	maxRate int
	windows map[string]*rateWindow
}

type rateWindow struct {
	secStart time.Time
	count    int
	lastVal  any
}

// NewExprRateLimiter builds a rate limiter allowing maxPerSec evaluations per key.
func NewExprRateLimiter(maxPerSec int) *ExprRateLimiter {
	if maxPerSec <= 0 {
		maxPerSec = 20
	}
	return &ExprRateLimiter{maxRate: maxPerSec, windows: make(map[string]*rateWindow)}
}

// Allow reports whether key can evaluate now; if false, returns the last cached value.
func (r *ExprRateLimiter) Allow(key string, now time.Time) (bool, any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.windows) > 256 {
		for k, win := range r.windows {
			if now.Sub(win.secStart) >= time.Minute {
				delete(r.windows, k)
			}
		}
	}
	w, ok := r.windows[key]
	if !ok || now.Sub(w.secStart) >= time.Second {
		if !ok {
			w = &rateWindow{}
			r.windows[key] = w
		}
		w.secStart = now
		w.count = 1
		return true, w.lastVal
	}
	if w.count >= r.maxRate {
		return false, w.lastVal
	}
	w.count++
	return true, w.lastVal
}

// Store saves the latest evaluated value for rate-limited fallback.
func (r *ExprRateLimiter) Store(key string, val any) {
	r.mu.Lock()
	if w, ok := r.windows[key]; ok {
		w.lastVal = val
	} else {
		r.windows[key] = &rateWindow{secStart: time.Now(), count: 1, lastVal: val}
	}
	r.mu.Unlock()
}

// ResolveExpressionVars evaluates all global named expressions with DFS cycle detection and rate limiting.
func ResolveExpressionVars(exprs map[string]string, baseLookup func(string) any, limiter *ExprRateLimiter) (map[string]any, map[string]error) {
	return ResolveExpressionVarsCached(exprs, baseLookup, limiter, nil)
}

// ResolveExpressionVarsCached evaluates all global named expressions using cache when non-nil.
func ResolveExpressionVarsCached(exprs map[string]string, baseLookup func(string) any, limiter *ExprRateLimiter, cache *ExprCache) (map[string]any, map[string]error) {
	results := make(map[string]any, len(exprs))
	errs := make(map[string]error)
	visiting := make(map[string]bool)
	visited := make(map[string]bool)

	var resolve func(name string) (any, error)
	resolve = func(name string) (any, error) {
		if visited[name] {
			return results[name], errs[name]
		}
		if visiting[name] {
			return nil, fmt.Errorf("circular dependency detected on expression variable %q", name)
		}
		src, ok := exprs[name]
		if !ok {
			return nil, nil
		}
		if limiter != nil {
			allowed, cached := limiter.Allow("var."+name, time.Now())
			if !allowed {
				errs[name] = fmt.Errorf("expression %q rate limited", name)
				results[name] = cached
				return cached, errs[name]
			}
		}
		visiting[name] = true
		val, err := EvalExpressionCached(cache, "var."+name, src, func(ident string) (any, error) {
			if strings.HasPrefix(ident, "var.") {
				ref := strings.TrimPrefix(ident, "var.")
				if _, exists := exprs[ref]; exists {
					return resolve(ref)
				}
				if baseLookup != nil {
					return baseLookup(ident), nil
				}
				return nil, nil
			}
			if baseLookup != nil {
				return baseLookup(ident), nil
			}
			return nil, nil
		})
		delete(visiting, name)
		visited[name] = true
		if err != nil {
			errs[name] = err
			return nil, err
		}
		results[name] = val
		if limiter != nil {
			limiter.Store("var."+name, val)
		}
		return val, nil
	}

	for name := range exprs {
		_, _ = resolve(name)
	}
	return results, errs
}
