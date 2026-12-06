// Package artwork resolves album cover URLs from the iTunes Search API.
package artwork

import (
	"strings"

	"golang.org/x/text/unicode/norm"
)

// NormalizeForMatch reduces a name to lowercase ASCII letters and digits so
// "Beyoncé", "BEYONCE" and "beyonce!" all compare equal.
func NormalizeForMatch(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(norm.NFKD.String(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// LooseMatch reports whether one normalised name contains the other. Both
// must be non-empty: an empty key would otherwise match everything.
func LooseMatch(a, b string) bool {
	ka, kb := NormalizeForMatch(a), NormalizeForMatch(b)
	if ka == "" || kb == "" {
		return false
	}
	return strings.Contains(ka, kb) || strings.Contains(kb, ka)
}
