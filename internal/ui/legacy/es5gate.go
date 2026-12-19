// Package legacy provides the Tier 3 (legacy) client UI with ES5 syntax enforcement.
package legacy

import (
	"unicode"
)

// Violation represents a single ES5 syntax violation found during scanning.
type Violation struct {
	File  string // Source file path or identifier
	Line  int    // 1-based line number of the violation
	Token string // The offending ES2015+ token/construct
}

// CheckES5 scans JavaScript source for ES2015+ syntax violations.
// It returns a slice of violations with file, line, and token information.
// Comments (both // and /* */) and string literals (', ", and `) are
// skipped to avoid false positives on keywords appearing in comments or strings.
func CheckES5(file, src string) []Violation {
	var violations []Violation

	// State for scanning
	inSingleQuote := false
	inDoubleQuote := false
	inBacktick := false
	inSingleLineComment := false
	inMultiLineComment := false
	escaped := false

	line := 1
	runes := []rune(src)

	for i := 0; i < len(runes); i++ {
		ch := runes[i]

		// Handle newlines
		if ch == '\n' {
			line++
			inSingleLineComment = false
			escaped = false
			continue
		}

		// Handle escape sequences inside strings
		if escaped && (inSingleQuote || inDoubleQuote || inBacktick) {
			escaped = false
			continue
		}
		if ch == '\\' && (inSingleQuote || inDoubleQuote || inBacktick) {
			escaped = true
			continue
		}

		// Handle comment start/end
		if !inSingleQuote && !inDoubleQuote && !inBacktick && !inMultiLineComment && !inSingleLineComment {
			// Check for single-line comment
			if ch == '/' && i+1 < len(runes) && runes[i+1] == '/' {
				inSingleLineComment = true
				i++ // skip next char
				continue
			}
			// Check for multi-line comment start
			if ch == '/' && i+1 < len(runes) && runes[i+1] == '*' {
				inMultiLineComment = true
				i++ // skip next char
				continue
			}
		}

		if inMultiLineComment && !inSingleQuote && !inDoubleQuote && !inBacktick {
			// Check for multi-line comment end
			if ch == '*' && i+1 < len(runes) && runes[i+1] == '/' {
				inMultiLineComment = false
				i++ // skip next char
			}
			continue
		}

		if inSingleLineComment {
			continue
		}

		// Track string literal state (only when not in comments)
		if !inMultiLineComment && !inSingleLineComment {
			if ch == '\'' && !inDoubleQuote && !inBacktick {
				inSingleQuote = !inSingleQuote
				continue
			}
			if ch == '"' && !inSingleQuote && !inBacktick {
				inDoubleQuote = !inDoubleQuote
				continue
			}
			if ch == '`' && !inSingleQuote && !inDoubleQuote {
				inBacktick = !inBacktick
				// Backtick itself is a violation if it opens a template literal
				if inBacktick {
					violations = append(violations, Violation{
						File:  file,
						Line:  line,
						Token: "` (template literal)",
					})
				}
				continue
			}
		}

		// Skip if inside any string or comment
		if inSingleQuote || inDoubleQuote || inBacktick || inMultiLineComment || inSingleLineComment {
			continue
		}

		// Now we're in actual code - check for violations

		// Spread/rest operator (...)
		if ch == '.' && i+2 < len(runes) && runes[i+1] == '.' && runes[i+2] == '.' {
			violations = append(violations, Violation{
				File:  file,
				Line:  line,
				Token: "... (spread/rest operator)",
			})
			i += 2 // skip the next two dots
			continue
		}

		// Nullish coalescing (??)
		if ch == '?' && i+1 < len(runes) && runes[i+1] == '?' {
			violations = append(violations, Violation{
				File:  file,
				Line:  line,
				Token: "?? (nullish coalescing)",
			})
			i++ // skip next char
			continue
		}

		// Optional chaining (?.)
		if ch == '?' && i+1 < len(runes) && runes[i+1] == '.' {
			// Check if followed by identifier start or [
			if i+2 < len(runes) {
				next := runes[i+2]
				if unicode.IsLetter(next) || next == '_' || next == '$' || next == '[' {
					violations = append(violations, Violation{
						File:  file,
						Line:  line,
						Token: "?. (optional chaining)",
					})
					i++ // skip next char
					continue
				}
			}
		}

		// Arrow function (=>)
		if ch == '=' && i+1 < len(runes) && runes[i+1] == '>' {
			violations = append(violations, Violation{
				File:  file,
				Line:  line,
				Token: "=> (arrow function)",
			})
			i++ // skip next char
			continue
		}

		// Check for keywords (whole word match)
		if unicode.IsLetter(ch) || ch == '_' || ch == '$' {
			// Try to match each keyword
			keywords := []string{
				"class", "const", "let", "async", "await",
				"yield", "extends", "super", "import", "export",
			}
			for _, kw := range keywords {
				if matchKeyword(runes, i, kw) {
					// Verify word boundaries
					if isWordBoundary(runes, i, len(kw)) {
						violations = append(violations, Violation{
							File:  file,
							Line:  line,
							Token: kw,
						})
						i += len(kw) - 1 // skip the rest of the keyword
						break
					}
				}
			}
		}
	}

	return violations
}

// matchKeyword checks if the keyword matches at position i in runes.
func matchKeyword(runes []rune, i int, keyword string) bool {
	kwRunes := []rune(keyword)
	if i+len(kwRunes) > len(runes) {
		return false
	}
	for j := 0; j < len(kwRunes); j++ {
		if runes[i+j] != kwRunes[j] {
			return false
		}
	}
	return true
}

// isWordBoundary checks if the keyword at position i with length kwLen
// is a whole word (not part of a longer identifier).
func isWordBoundary(runes []rune, i int, kwLen int) bool {
	// Check character before
	if i > 0 {
		prev := runes[i-1]
		if unicode.IsLetter(prev) || unicode.IsDigit(prev) || prev == '_' || prev == '$' {
			return false
		}
	}
	// Check character after
	endIdx := i + kwLen
	if endIdx < len(runes) {
		next := runes[endIdx]
		if unicode.IsLetter(next) || unicode.IsDigit(next) || next == '_' || next == '$' {
			return false
		}
	}
	return true
}
