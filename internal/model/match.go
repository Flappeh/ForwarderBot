package model

import (
	"regexp"
	"strings"
)

// MatchAny reports whether text contains any keyword as a whole word (case-insensitive).
// Blank keywords are ignored.
func MatchAny(keywords []string, text string) bool {
	for _, k := range keywords {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		re := regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])` + regexp.QuoteMeta(k) + `($|[^\p{L}\p{N}_])`)
		if re.MatchString(text) {
			return true
		}
	}
	return false
}
