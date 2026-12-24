package transport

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
// Comments (// and /* */), string literals (', "), and regex literals (/pattern/flags)
// are skipped cleanly using token-aware regex-start tracking so regex contents such as
// /['"`]|=>/ do not corrupt quote state or trigger false positives.
func CheckES5(file, src string) []Violation {
	var violations []Violation

	inSingleQuote := false
	inDoubleQuote := false
	inBacktick := false
	inSingleLineComment := false
	inMultiLineComment := false
	inRegex := false
	inRegexClass := false
	escaped := false
	canStartRegex := true

	line := 1
	runes := []rune(src)

	for i := 0; i < len(runes); i++ {
		ch := runes[i]

		if inRegex {
			if ch == '\n' || ch == '\r' {
				if ch == '\n' {
					line++
				}
				inRegex = false
				inRegexClass = false
				escaped = false
				canStartRegex = false
				continue
			}
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if inRegexClass {
				if ch == ']' {
					inRegexClass = false
				}
				continue
			}
			if ch == '[' {
				inRegexClass = true
				continue
			}
			if ch == '/' {
				inRegex = false
				for i+1 < len(runes) && isJSIdentPart(runes[i+1]) {
					i++
				}
				canStartRegex = false
			}
			continue
		}

		if inSingleLineComment {
			if ch == '\n' {
				line++
				inSingleLineComment = false
			}
			continue
		}

		if inMultiLineComment {
			if ch == '\n' {
				line++
				continue
			}
			if ch == '*' && i+1 < len(runes) && runes[i+1] == '/' {
				inMultiLineComment = false
				i++
			}
			continue
		}

		if inSingleQuote || inDoubleQuote || inBacktick {
			if ch == '\n' {
				line++
				escaped = false
				continue
			}
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if inSingleQuote && ch == '\'' {
				inSingleQuote = false
				canStartRegex = false
			} else if inDoubleQuote && ch == '"' {
				inDoubleQuote = false
				canStartRegex = false
			} else if inBacktick && ch == '`' {
				inBacktick = false
				canStartRegex = false
			}
			continue
		}

		if ch == '\n' {
			line++
			continue
		}
		if unicode.IsSpace(ch) {
			continue
		}

		// Comments take precedence over regex/division.
		if ch == '/' && i+1 < len(runes) {
			if runes[i+1] == '/' {
				inSingleLineComment = true
				i++
				continue
			}
			if runes[i+1] == '*' {
				inMultiLineComment = true
				i++
				continue
			}
		}

		if ch == '/' {
			if canStartRegex {
				inRegex = true
				inRegexClass = false
				escaped = false
				continue
			}
			if i+1 < len(runes) && runes[i+1] == '=' {
				i++
			}
			canStartRegex = true
			continue
		}

		if ch == '\'' {
			inSingleQuote = true
			escaped = false
			continue
		}
		if ch == '"' {
			inDoubleQuote = true
			escaped = false
			continue
		}
		if ch == '`' {
			inBacktick = true
			escaped = false
			violations = append(violations, Violation{
				File:  file,
				Line:  line,
				Token: "` (template literal)",
			})
			continue
		}

		// Spread/rest operator (...)
		if ch == '.' && i+2 < len(runes) && runes[i+1] == '.' && runes[i+2] == '.' {
			violations = append(violations, Violation{
				File:  file,
				Line:  line,
				Token: "... (spread/rest operator)",
			})
			i += 2
			canStartRegex = true
			continue
		}

		// Nullish coalescing (??)
		if ch == '?' && i+1 < len(runes) && runes[i+1] == '?' {
			violations = append(violations, Violation{
				File:  file,
				Line:  line,
				Token: "?? (nullish coalescing)",
			})
			i++
			canStartRegex = true
			continue
		}

		// Optional chaining (?.)
		if ch == '?' && i+1 < len(runes) && runes[i+1] == '.' && i+2 < len(runes) {
			next := runes[i+2]
			if unicode.IsLetter(next) || next == '_' || next == '$' || next == '[' {
				violations = append(violations, Violation{
					File:  file,
					Line:  line,
					Token: "?. (optional chaining)",
				})
				i++
				canStartRegex = false
				continue
			}
		}

		// Arrow function (=>)
		if ch == '=' && i+1 < len(runes) && runes[i+1] == '>' {
			violations = append(violations, Violation{
				File:  file,
				Line:  line,
				Token: "=> (arrow function)",
			})
			i++
			canStartRegex = true
			continue
		}

		// Increment / decrement operators cannot precede a regex literal.
		if (ch == '+' || ch == '-') && i+1 < len(runes) && runes[i+1] == ch {
			i++
			canStartRegex = false
			continue
		}

		// Identifiers & ES2015+ keywords.
		if isJSIdentStart(ch) {
			start := i
			for i+1 < len(runes) && isJSIdentPart(runes[i+1]) {
				i++
			}
			word := string(runes[start : i+1])
			isMemberProp := start > 0 && runes[start-1] == '.'
			if !isMemberProp && isES2015Keyword(word) {
				violations = append(violations, Violation{
					File:  file,
					Line:  line,
					Token: word,
				})
			}
			canStartRegex = !isMemberProp && keywordCanPrecedeRegex(word)
			continue
		}

		if unicode.IsDigit(ch) {
			canStartRegex = false
			continue
		}

		switch ch {
		case ')', ']', '}', '.':
			canStartRegex = false
		case '(', '[', '{', ',', ';', ':', '?', '=', '!', '&', '|', '^', '~', '<', '>', '+', '-', '*', '%':
			canStartRegex = true
		}
	}

	return violations
}

func isJSIdentStart(ch rune) bool {
	return unicode.IsLetter(ch) || ch == '_' || ch == '$'
}

func isJSIdentPart(ch rune) bool {
	return unicode.IsLetter(ch) || unicode.IsDigit(ch) || ch == '_' || ch == '$'
}

func isES2015Keyword(word string) bool {
	switch word {
	case "class", "const", "let", "async", "await",
		"yield", "extends", "super", "import", "export":
		return true
	default:
		return false
	}
}

func keywordCanPrecedeRegex(word string) bool {
	switch word {
	case "return", "throw", "case", "delete", "void",
		"typeof", "in", "instanceof", "new", "else",
		"do", "yield", "await", "export", "default":
		return true
	default:
		return false
	}
}
