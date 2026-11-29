// Package ingest provides bilingual FTS tokenization, pure-Go JPEG thumbnails, SSRF-safe fetching, and HTML sanitization.
package ingest

import (
	"strings"
	"unicode"
)

// TokenizeBilingual converts mixed Chinese/English/code text into a space-delimited token string
// suitable for stock PostgreSQL `to_tsvector('simple', fts_tokens)`.
//
// Rules:
//   - Contiguous CJK runs (len >= 2) emit overlapping bigrams (e.g. "数据库连接" -> "数据 据库 库连 连接");
//     single CJK characters emit themselves.
//   - ASCII words & code identifiers preserve the full lowercased identifier (e.g. "econnrefused",
//     "err_connection_reset") and also emit sub-tokens split on `_`, `-`, and camelCase boundaries so
//     both exact error codes and partial terms match with high recall.
func TokenizeBilingual(input string) string {
	tokens := extractBilingualTokens(input, false)
	return strings.Join(tokens, " ")
}

// BuildTSQuery converts a user search query using the exact same bilingual tokenizer into a safe
// PostgreSQL `to_tsquery('simple', ...)` expression. All tsquery metacharacters are stripped.
func BuildTSQuery(query string) string {
	tokens := extractBilingualTokens(query, true)
	if len(tokens) == 0 {
		return ""
	}
	return strings.Join(tokens, " & ")
}

func extractBilingualTokens(input string, dedupForQuery bool) []string {
	runes := []rune(input)
	n := len(runes)
	out := make([]string, 0, n/2+4)
	seen := make(map[string]struct{})

	emit := func(tok string) {
		if tok == "" {
			return
		}
		if dedupForQuery {
			if _, ok := seen[tok]; ok {
				return
			}
			seen[tok] = struct{}{}
		}
		out = append(out, tok)
	}

	i := 0
	for i < n {
		r := runes[i]
		switch {
		case isCJK(r):
			start := i
			for i < n && isCJK(runes[i]) {
				i++
			}
			cjkRun := runes[start:i]
			if len(cjkRun) == 1 {
				emit(string(cjkRun))
			} else {
				for j := 0; j < len(cjkRun)-1; j++ {
					emit(string(cjkRun[j : j+2]))
				}
			}

		case isIdentRune(r):
			start := i
			for i < n && isIdentRune(runes[i]) {
				i++
			}
			raw := string(runes[start:i])
			cleaned := trimEdgePunct(raw)
			if cleaned == "" {
				continue
			}
			lower := strings.ToLower(cleaned)
			emit(lower)

			// Emit split sub-tokens for snake_case / kebab-case / camelCase identifiers
			// only when indexing (for queries, full token is preferred so exact codes stay precise).
			if !dedupForQuery {
				for _, sub := range splitIdentifierParts(cleaned) {
					subLower := strings.ToLower(sub)
					if subLower != "" && subLower != lower {
						emit(subLower)
					}
				}
			}

		default:
			i++
		}
	}
	return out
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r)
}

func isIdentRune(r rune) bool {
	return (r >= 'a' && r <= 'z') ||
		(r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') ||
		r == '_' || r == '-'
}

func trimEdgePunct(s string) string {
	return strings.Trim(s, "_-")
}

func splitIdentifierParts(ident string) []string {
	var parts []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			parts = append(parts, string(cur))
			cur = cur[:0]
		}
	}

	runes := []rune(ident)
	for i, r := range runes {
		if r == '_' || r == '-' {
			flush()
			continue
		}
		if i > 0 && unicode.IsUpper(r) && unicode.IsLower(runes[i-1]) {
			flush()
		}
		cur = append(cur, r)
	}
	flush()
	return parts
}
