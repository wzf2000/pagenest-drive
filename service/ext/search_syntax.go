package ext

import (
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxSearchSyntaxInputBytes = 512
	maxSearchSyntaxTokens     = 32
	maxSearchSyntaxExtCount   = 16
	maxSearchSyntaxPathLen    = 256
)

var (
	searchExtTokenRe  = regexp.MustCompile(`^[a-z0-9_-]{1,16}$`)
	searchSizeTokenRe = regexp.MustCompile(`(?i)^(>=|<=|>|<|=)?(\d+(?:\.\d+)?)(b|kb|mb|gb)?$`)
	searchDateDayRe   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	searchDateMonthRe = regexp.MustCompile(`^\d{4}-\d{2}$`)
)

// ParsedSearchFiltersDTO describes structured filter tokens extracted from a search query string
// (or merged with explicit HTTP query parameters) for transparent display in the UI.
type ParsedSearchFiltersDTO struct {
	Keywords   string   `json:"keywords,omitempty"`
	Extensions []string `json:"ext,omitempty"`
	PathPrefix string   `json:"in,omitempty"`
	Starred    *bool    `json:"starred,omitempty"`
	MinSize    int64    `json:"min_size,omitempty"`
	MaxSize    int64    `json:"max_size,omitempty"`
	After      string   `json:"after,omitempty"`
	Before     string   `json:"before,omitempty"`
	Tokens     []string `json:"tokens,omitempty"`
}

// HasFilters reports whether any structured filter field is active.
func (f *ParsedSearchFiltersDTO) HasFilters() bool {
	if f == nil {
		return false
	}
	return len(f.Extensions) > 0 ||
		f.PathPrefix != "" ||
		f.Starred != nil ||
		f.MinSize > 0 ||
		f.MaxSize > 0 ||
		f.After != "" ||
		f.Before != ""
}

// ParsedSearchSyntax holds both the JSON-safe filter summary and parsed UTC time bounds.
type ParsedSearchSyntax struct {
	ParsedSearchFiltersDTO
	ModifiedAfter  *time.Time
	ModifiedBefore *time.Time
	MaxSizeZero    bool // true when user explicitly asked for size:<1b
}

// ParseSearchSyntax parses structured filter tokens mixed with free-text keywords.
// Supported tokens: ext:pdf,md | in:/Research | starred:true | is:starred |
// size:>10mb | size:<500kb | after:2026-01-01 | before:2026-12-31.
// Malformed or potentially unsafe tokens remain literal keywords so parameterized SQL/FTS
// handles them safely without weakening isolation.
func ParseSearchSyntax(raw string) ParsedSearchSyntax {
	var out ParsedSearchSyntax
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return out
	}
	if len(trimmed) > maxSearchSyntaxInputBytes {
		trimmed = trimmed[:maxSearchSyntaxInputBytes]
	}

	rawTokens := tokenizeSearchInput(trimmed)
	if len(rawTokens) > maxSearchSyntaxTokens {
		rawTokens = rawTokens[:maxSearchSyntaxTokens]
	}

	var keywords []string
	var extList []string
	extSeen := make(map[string]struct{})

	for _, tok := range rawTokens {
		rawTok := tok.raw
		key, val, hasColon := splitSearchToken(tok.value)
		if !hasColon || val == "" {
			keywords = append(keywords, tok.value)
			continue
		}

		matched := false
		switch strings.ToLower(key) {
		case "ext":
			parsedExts, ok := parseExtSyntaxValue(val)
			if ok {
				for _, e := range parsedExts {
					if _, exists := extSeen[e]; !exists && len(extList) < maxSearchSyntaxExtCount {
						extSeen[e] = struct{}{}
						extList = append(extList, e)
					}
				}
				matched = true
			}
		case "in":
			normalized, ok := normalizeFilterPathValue(val)
			if ok {
				out.PathPrefix = normalized
				matched = true
			}
		case "starred":
			switch strings.ToLower(val) {
			case "true", "1", "yes":
				v := true
				out.Starred = &v
				matched = true
			case "false", "0", "no":
				v := false
				out.Starred = &v
				matched = true
			}
		case "is":
			if strings.EqualFold(val, "starred") {
				v := true
				out.Starred = &v
				matched = true
			}
		case "size":
			minVal, maxVal, zeroCap, ok := parseSizeSyntaxValue(val)
			if ok {
				if minVal > 0 && (out.MinSize == 0 || minVal > out.MinSize) {
					out.MinSize = minVal
				}
				if zeroCap {
					out.MaxSizeZero = true
					out.MaxSize = 0
				} else if maxVal > 0 && !out.MaxSizeZero && (out.MaxSize == 0 || maxVal < out.MaxSize) {
					out.MaxSize = maxVal
				}
				matched = true
			}
		case "after":
			t, canonical, ok := parseDateBound(val, false)
			if ok {
				if out.ModifiedAfter == nil || t.After(*out.ModifiedAfter) {
					tt := t
					out.ModifiedAfter = &tt
					out.After = canonical
				}
				matched = true
			}
		case "before":
			t, canonical, ok := parseDateBound(val, true)
			if ok {
				if out.ModifiedBefore == nil || t.Before(*out.ModifiedBefore) {
					tt := t
					out.ModifiedBefore = &tt
					out.Before = canonical
				}
				matched = true
			}
		}

		if matched {
			out.Tokens = append(out.Tokens, rawTok)
		} else {
			keywords = append(keywords, tok.value)
		}
	}

	out.Extensions = extList
	out.Keywords = strings.TrimSpace(strings.Join(keywords, " "))
	return out
}

type searchTokenPart struct {
	raw   string
	value string
}

// tokenizeSearchInput splits on whitespace while allowing quoted values such as in:"/My Folder".
func tokenizeSearchInput(input string) []searchTokenPart {
	var tokens []searchTokenPart
	n := len(input)
	i := 0
	for i < n {
		for i < n && (input[i] == ' ' || input[i] == '\t' || input[i] == '\n' || input[i] == '\r') {
			i++
		}
		if i >= n {
			break
		}
		start := i
		var val strings.Builder
		inQuote := byte(0)
		for i < n {
			ch := input[i]
			if inQuote != 0 {
				if ch == inQuote {
					inQuote = 0
					i++
					continue
				}
				val.WriteByte(ch)
				i++
				continue
			}
			if ch == '"' || ch == '\'' {
				inQuote = ch
				i++
				continue
			}
			if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
				break
			}
			val.WriteByte(ch)
			i++
		}
		raw := input[start:i]
		v := strings.TrimSpace(val.String())
		if v != "" {
			tokens = append(tokens, searchTokenPart{raw: raw, value: v})
		}
	}
	return tokens
}

func splitSearchToken(tok string) (string, string, bool) {
	idx := strings.IndexByte(tok, ':')
	if idx <= 0 || idx >= len(tok)-1 {
		return "", "", false
	}
	return tok[:idx], strings.TrimSpace(tok[idx+1:]), true
}

func parseExtSyntaxValue(val string) ([]string, bool) {
	parts := strings.Split(val, ",")
	if len(parts) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(p), "."))
		if ext == "" || !searchExtTokenRe.MatchString(ext) {
			return nil, false
		}
		out = append(out, ext)
	}
	return out, len(out) > 0
}

// normalizeFilterPathValue validates user-supplied `in:` prefixes, rejecting traversal or vault paths.
func normalizeFilterPathValue(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" || len(v) > maxSearchSyntaxPathLen {
		return "", false
	}
	if strings.ContainsRune(v, 0) || strings.Contains(v, `\`) {
		return "", false
	}
	for _, r := range v {
		if r < 0x20 {
			return "", false
		}
	}
	for _, seg := range strings.Split(v, "/") {
		if seg == ".." {
			return "", false
		}
	}
	if !strings.HasPrefix(v, "/") {
		v = "/" + v
	}
	cleaned := path.Clean(v)
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}
	lower := strings.ToLower(cleaned)
	if lower == "/vault" || strings.HasPrefix(lower, "/vault/") {
		return "", false
	}
	return cleaned, true
}

func parseSizeSyntaxValue(raw string) (minSize int64, maxSize int64, maxZero bool, ok bool) {
	m := searchSizeTokenRe.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) != 4 {
		return 0, 0, false, false
	}
	op := m[1]
	num, err := strconv.ParseFloat(m[2], 64)
	if err != nil || math.IsNaN(num) || math.IsInf(num, 0) || num < 0 {
		return 0, 0, false, false
	}
	unit := strings.ToLower(m[3])
	mult := float64(1)
	switch unit {
	case "", "b":
		mult = 1
	case "kb":
		mult = 1024
	case "mb":
		mult = 1024 * 1024
	case "gb":
		mult = 1024 * 1024 * 1024
	default:
		return 0, 0, false, false
	}
	scaled := num * mult
	if scaled > float64(math.MaxInt64/2) {
		return 0, 0, false, false
	}
	bytes := int64(math.Round(scaled))

	switch op {
	case ">":
		if bytes < math.MaxInt64 {
			return bytes + 1, 0, false, true
		}
		return bytes, 0, false, true
	case ">=":
		return bytes, 0, false, true
	case "<":
		if bytes <= 1 {
			return 0, 0, bytes == 1, bytes == 1
		}
		return 0, bytes - 1, false, true
	case "<=":
		if bytes == 0 {
			return 0, 0, true, true
		}
		return 0, bytes, false, true
	case "", "=":
		if bytes == 0 {
			return 0, 0, true, true
		}
		return bytes, bytes, false, true
	default:
		return 0, 0, false, false
	}
}

func parseDateBound(raw string, endOfPeriod bool) (time.Time, string, bool) {
	v := strings.TrimSpace(raw)
	if searchDateDayRe.MatchString(v) {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			return time.Time{}, "", false
		}
		t = t.UTC()
		if endOfPeriod {
			t = t.Add(24*time.Hour - time.Nanosecond)
		}
		return t, v, true
	}
	if searchDateMonthRe.MatchString(v) {
		t, err := time.Parse("2006-01", v)
		if err != nil {
			return time.Time{}, "", false
		}
		t = t.UTC()
		if endOfPeriod {
			t = t.AddDate(0, 1, 0).Add(-time.Nanosecond)
		}
		return t, v, true
	}
	return time.Time{}, "", false
}
