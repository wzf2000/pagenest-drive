package search

import (
	"html"
	"sort"
	"strings"
	"unicode"
)

const defaultSnippetMaxRunes = 180

// ParsedQuery breaks user search input into normalized terms and dialect hints.
type ParsedQuery struct {
	Terms           []string
	FTSSafeTokens   []string
	HasCJK          bool
	HasShortOrPunct bool
}

// ParseQuery extracts normalized search terms and classifies whether CJK or short/punctuated tokens are present.
func ParseQuery(raw string) ParsedQuery {
	var out ParsedQuery
	seen := make(map[string]struct{})
	ftsSeen := make(map[string]struct{})

	tokens := splitQuotedTerms(raw)
	for _, tok := range tokens {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		key := strings.ToLower(tok)
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			out.Terms = append(out.Terms, tok)
		}

		runeCount := 0
		hasPunctOrSpace := false
		for _, r := range tok {
			runeCount++
			if isCJKRune(r) {
				out.HasCJK = true
			} else if !isASCIIWordRune(r) {
				hasPunctOrSpace = true
			}
		}
		if hasPunctOrSpace || runeCount < 3 {
			out.HasShortOrPunct = true
		}

		// Extract alphanumeric sub-tokens safe for FTS5 / MySQL BOOLEAN MODE.
		for _, sub := range splitAlphaNumSubtokens(tok) {
			if len(sub) < 2 {
				continue
			}
			subLower := strings.ToLower(sub)
			if _, ok := ftsSeen[subLower]; !ok {
				ftsSeen[subLower] = struct{}{}
				out.FTSSafeTokens = append(out.FTSSafeTokens, subLower)
			}
		}
	}

	return out
}

func splitQuotedTerms(raw string) []string {
	var terms []string
	var cur strings.Builder
	inQuote := false
	for _, r := range raw {
		switch {
		case r == '"':
			if inQuote {
				if cur.Len() > 0 {
					terms = append(terms, cur.String())
					cur.Reset()
				}
				inQuote = false
			} else {
				if cur.Len() > 0 {
					terms = append(terms, cur.String())
					cur.Reset()
				}
				inQuote = true
			}
		case unicode.IsSpace(r) && !inQuote:
			if cur.Len() > 0 {
				terms = append(terms, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		terms = append(terms, cur.String())
	}
	return terms
}

func splitAlphaNumSubtokens(s string) []string {
	var parts []string
	var cur strings.Builder
	for _, r := range s {
		if isASCIIWordRune(r) {
			cur.WriteRune(r)
		} else if cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

func isASCIIWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func isCJKRune(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

type runeSpan struct {
	start int
	end   int
}

// BuildSnippet builds an HTML-safe highlighted snippet (<mark>...</mark> with escaped text),
// a plain text snippet window, matched terms, and match_in classification ("name", "content", "both").
func BuildSnippet(fileName, content string, terms []string, maxRunes int) (snippetHTML, snippetText string, matchedTerms []string, matchIn string) {
	if maxRunes <= 0 {
		maxRunes = defaultSnippetMaxRunes
	}

	if len(terms) == 0 {
		trimmed := trimSnippetText(content, maxRunes)
		return html.EscapeString(trimmed), trimmed, nil, "name"
	}

	nameRunes := []rune(fileName)
	nameLower := toLowerRunes(nameRunes)
	contentRunes := []rune(content)
	contentLower := toLowerRunes(contentRunes)

	nameHit := false
	contentHit := false
	var spans []runeSpan
	matchedSet := make(map[string]struct{})

	for _, term := range terms {
		term = strings.TrimSpace(term)
		if term == "" {
			continue
		}
		termLower := toLowerRunes([]rune(term))
		if len(termLower) == 0 {
			continue
		}

		if idx := indexRuneSlice(nameLower, termLower, 0); idx >= 0 {
			nameHit = true
			matchedSet[term] = struct{}{}
		}

		pos := 0
		for pos < len(contentLower) {
			idx := indexRuneSlice(contentLower, termLower, pos)
			if idx < 0 {
				break
			}
			contentHit = true
			matchedSet[term] = struct{}{}
			spans = append(spans, runeSpan{start: idx, end: idx + len(termLower)})
			pos = idx + len(termLower)
			if len(spans) >= 64 {
				break
			}
		}
	}

	for _, term := range terms {
		if _, ok := matchedSet[term]; ok {
			matchedTerms = append(matchedTerms, term)
		}
	}

	switch {
	case nameHit && contentHit:
		matchIn = "both"
	case contentHit:
		matchIn = "content"
	default:
		matchIn = "name"
	}

	if len(contentRunes) == 0 {
		return "", "", matchedTerms, matchIn
	}

	if len(spans) == 0 {
		trimmed := trimSnippetText(content, maxRunes)
		return html.EscapeString(trimmed), trimmed, matchedTerms, matchIn
	}

	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end < spans[j].end
	})

	// Center window around the first match with generous leading context.
	first := spans[0]
	lead := maxRunes / 4
	winStart := first.start - lead
	if winStart < 0 {
		winStart = 0
	}
	winEnd := winStart + maxRunes
	if winEnd > len(contentRunes) {
		winEnd = len(contentRunes)
		if winEnd-maxRunes > 0 {
			winStart = winEnd - maxRunes
		} else {
			winStart = 0
		}
	}

	// Snap window boundaries slightly outward/inward to avoid splitting ASCII words.
	if winStart > 0 {
		for k := winStart; k < min(first.start, winStart+16); k++ {
			if unicode.IsSpace(contentRunes[k]) {
				winStart = k + 1
				break
			}
		}
	}
	if winEnd < len(contentRunes) {
		for k := winEnd; k > max(first.end, winEnd-16); k-- {
			if unicode.IsSpace(contentRunes[k-1]) {
				winEnd = k - 1
				break
			}
		}
	}

	// Merge spans overlapping [winStart, winEnd].
	var merged []runeSpan
	for _, sp := range spans {
		if sp.end <= winStart || sp.start >= winEnd {
			continue
		}
		s := max(sp.start, winStart)
		e := min(sp.end, winEnd)
		if len(merged) > 0 && s <= merged[len(merged)-1].end {
			if e > merged[len(merged)-1].end {
				merged[len(merged)-1].end = e
			}
		} else {
			merged = append(merged, runeSpan{start: s, end: e})
		}
	}

	var plainBuf strings.Builder
	var htmlBuf strings.Builder
	if winStart > 0 {
		plainBuf.WriteString("...")
		htmlBuf.WriteString("...")
	}

	cursor := winStart
	for _, sp := range merged {
		if sp.start > cursor {
			seg := normalizeSnippetWhitespace(string(contentRunes[cursor:sp.start]))
			plainBuf.WriteString(seg)
			htmlBuf.WriteString(html.EscapeString(seg))
		}
		matchSeg := normalizeSnippetWhitespace(string(contentRunes[sp.start:sp.end]))
		plainBuf.WriteString(matchSeg)
		htmlBuf.WriteString("<mark>")
		htmlBuf.WriteString(html.EscapeString(matchSeg))
		htmlBuf.WriteString("</mark>")
		cursor = sp.end
	}
	if cursor < winEnd {
		seg := normalizeSnippetWhitespace(string(contentRunes[cursor:winEnd]))
		plainBuf.WriteString(seg)
		htmlBuf.WriteString(html.EscapeString(seg))
	}
	if winEnd < len(contentRunes) {
		plainBuf.WriteString("...")
		htmlBuf.WriteString("...")
	}

	return htmlBuf.String(), plainBuf.String(), matchedTerms, matchIn
}

func trimSnippetText(content string, maxRunes int) string {
	clean := strings.TrimSpace(normalizeSnippetWhitespace(content))
	if clean == "" {
		return ""
	}
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	return string(runes[:maxRunes]) + "..."
}

func normalizeSnippetWhitespace(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
}

func toLowerRunes(in []rune) []rune {
	out := make([]rune, len(in))
	for i, r := range in {
		out[i] = unicode.ToLower(r)
	}
	return out
}

func indexRuneSlice(haystack, needle []rune, start int) int {
	if len(needle) == 0 || start < 0 || start+len(needle) > len(haystack) {
		return -1
	}
	limit := len(haystack) - len(needle)
	first := needle[0]
	for i := start; i <= limit; i++ {
		if haystack[i] != first {
			continue
		}
		matched := true
		for j := 1; j < len(needle); j++ {
			if haystack[i+j] != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}
