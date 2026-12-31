// Package vendor compares store names that are typed or scanned with different spellings.
package vendor

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Key reduces a vendor name to the form used for comparison: lower case letters and digits without
// accents, so "LIDL", " Lidl " and "lidl" are one vendor. It is empty for names without any.
func Key(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, norm.NFKD.String(name))
}

// Same reports whether two names mean the same vendor.
func Same(a, b string) bool { return Key(a) == Key(b) }

// Unique drops empty names and other spellings of a name already seen, and sorts the rest by key.
func Unique(names []string) []string {
	seen := map[string]struct{}{}
	out := []string{}
	for _, n := range names {
		k := Key(n)
		if _, dup := seen[k]; dup || k == "" {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, strings.TrimSpace(n))
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(Key(a), Key(b)) })
	return out
}

// Keys returns the key of each name.
func Keys(names []string) []string {
	keys := make([]string, len(names))
	for i, n := range names {
		keys[i] = Key(n)
	}
	return keys
}
