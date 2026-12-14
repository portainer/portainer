// Package namefold compares and lowercases names ignoring case, without
// letting look-alike characters stand in for other letters.
//
// Unicode case folding also maps variant characters such as U+212A KELVIN
// SIGN to "k", U+017F LATIN SMALL LETTER LONG S to "s" and U+1C80 CYRILLIC
// SMALL LETTER ROUNDED VE to U+0432, so two names an identity provider keeps
// distinct would match. Here only a letter that converts to its other case
// and back to itself folds. Every other character matches only itself.
package namefold

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Equal reports whether a and b are equal ignoring case, where a variant
// character matches only itself.
func Equal(a, b string) bool {
	for a != "" && b != "" {
		ra, sizeA := utf8.DecodeRuneInString(a)
		rb, sizeB := utf8.DecodeRuneInString(b)
		same := a[:sizeA] == b[:sizeB]
		a, b = a[sizeA:], b[sizeB:]

		if same {
			continue
		}

		if !foldable(ra) || !foldable(rb) || !strings.EqualFold(string(ra), string(rb)) {
			return false
		}
	}

	return a == b
}

// ToLower returns s with every letter lowercased except variant characters,
// which stay unchanged.
func ToLower(s string) string {
	return strings.Map(func(r rune) rune {
		if !foldable(r) {
			return r
		}

		return unicode.ToLower(r)
	}, s)
}

func foldable(r rune) bool {
	if r < utf8.RuneSelf {
		return true
	}

	if r == utf8.RuneError {
		return false
	}

	return unicode.ToUpper(unicode.ToLower(r)) == r || unicode.ToLower(unicode.ToUpper(r)) == r
}
