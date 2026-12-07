// Package artwork resolves album cover URLs from the iTunes Search API.
package artwork

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// NormalizeForMatch reduces a name so that case, punctuation and Latin
// accents do not affect the comparison: "Beyoncé", "BEYONCE" and "beyonce!"
// all become "beyonce". Letters from other scripts are kept, so "東京事変"
// still matches itself; an empty result means the name had no letters or
// digits at all.
func NormalizeForMatch(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(norm.NFKD.String(s)) {
		if unicode.IsLetter(r) || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CacheKey is the artwork cache key. Names that normalize to the same letters
// share an entry ("Beyoncé" / "BEYONCE"). A name with no letters or digits
// keeps its own trimmed text, so two symbol-only albums do not share a miss.
func CacheKey(artist, album string) string {
	return cachePart(artist) + "\x1f" + cachePart(album)
}

func cachePart(s string) string {
	if n := NormalizeForMatch(s); n != "" {
		return n
	}
	return "\x00" + strings.ToLower(strings.TrimSpace(s))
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

// stripLeadingArticle removes a leading "The" so "The Beatles" and "Beatles"
// can be treated as the same catalogue name. It only strips the word, never
// a prefix of a single token ("Therapy" stays "Therapy").
func stripLeadingArticle(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 4 && strings.EqualFold(s[:4], "the ") {
		return strings.TrimSpace(s[4:])
	}
	return s
}

// SameCatalogueArtist reports whether two artist names refer to the same
// catalogue entry. The search fallback that lists an artist's albums only
// has the artist row to go on, so a collaboration credit must not qualify,
// but a leading "The" must.
func SameCatalogueArtist(want, got string) bool {
	nw, ng := NormalizeForMatch(want), NormalizeForMatch(got)
	if nw == "" || ng == "" {
		return false
	}
	if nw == ng {
		return true
	}
	aw, ag := NormalizeForMatch(stripLeadingArticle(want)), NormalizeForMatch(stripLeadingArticle(got))
	return aw != "" && aw == ag
}

// nameRank scores how well got names the thing want asked for.
// 4 is a case-insensitive exact string, 3 the same letters, 1 a substring,
// 0 no match. Exact beats substring so a deluxe or remastered row does not
// hide the album itself. A leading "The" is not stripped here: "Wall" would
// otherwise beat "The Wall (Remastered)". Catalogue lookup handles "The"
// separately, where the only choice is which artist to list.
func nameRank(want, got string) int {
	wt, gt := strings.TrimSpace(want), strings.TrimSpace(got)
	if wt == "" || gt == "" {
		return 0
	}
	if strings.EqualFold(wt, gt) {
		return 4
	}
	nw, ng := NormalizeForMatch(wt), NormalizeForMatch(gt)
	if nw == "" || ng == "" {
		return 0
	}
	if nw == ng {
		return 3
	}
	if strings.Contains(nw, ng) || strings.Contains(ng, nw) {
		return 1
	}
	return 0
}
