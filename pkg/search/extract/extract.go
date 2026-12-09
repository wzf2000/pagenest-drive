package extract

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// MaxIndexedTextBytes caps the extracted UTF-8 payload per file at 512 KiB.
	MaxIndexedTextBytes = 512 * 1024

	maxPlainReadBytes = 8 * 1024 * 1024
	maxPDFReadBytes   = 24 * 1024 * 1024
)

var (
	// ErrUnsupportedType indicates the filename does not have a supported text/PDF extractor.
	ErrUnsupportedType = errors.New("unsupported file type for text extraction")
)

// Result contains extracted sanitized UTF-8 text and extraction metadata.
type Result struct {
	Text       string
	Extractor  string
	Skipped    bool
	SkipReason string
}

var markdownExts = map[string]bool{
	".md":       true,
	".markdown": true,
	".mdx":      true,
}

var plainExts = map[string]bool{
	".txt":  true,
	".log":  true,
	".csv":  true,
	".tsv":  true,
	".ini":  true,
	".conf": true,
	".cfg":  true,
	".env":  true,
	".rst":  true,
	".org":  true,
	".tex":  true,
}

var codeExts = map[string]bool{
	".json":       true,
	".jsonc":      true,
	".yaml":       true,
	".yml":        true,
	".toml":       true,
	".xml":        true,
	".html":       true,
	".htm":        true,
	".xhtml":      true,
	".svg":        true,
	".go":         true,
	".ts":         true,
	".tsx":        true,
	".js":         true,
	".jsx":        true,
	".mjs":        true,
	".cjs":        true,
	".py":         true,
	".rs":         true,
	".java":       true,
	".css":        true,
	".scss":       true,
	".less":       true,
	".sql":        true,
	".sh":         true,
	".bash":       true,
	".zsh":        true,
	".c":          true,
	".cpp":        true,
	".cc":         true,
	".h":          true,
	".hpp":        true,
	".rb":         true,
	".php":        true,
	".kt":         true,
	".swift":      true,
	".r":          true,
	".vue":        true,
	".svelte":     true,
	".proto":      true,
	".graphql":    true,
	".dockerfile": true,
}

var wellKnownPlainNames = map[string]string{
	"readme":     "plain",
	"license":    "plain",
	"licence":    "plain",
	"changelog":  "plain",
	"makefile":   "code",
	"dockerfile": "code",
	".gitignore": "plain",
	".env":       "plain",
}

var zipDocExts = map[string]string{
	".docx": "docx",
	".xlsx": "xlsx",
	".pptx": "pptx",
	".epub": "epub",
	".odt":  "odt",
}

// DetectExtractor returns the extractor category ("markdown", "plain", "code", "pdf", "docx", "xlsx", "pptx", "epub", "odt")
// or "" if the file should not have content extracted.
func DetectExtractor(filename string) string {
	base := strings.ToLower(strings.TrimSpace(filepath.Base(filename)))
	if base == "" {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(base))
	if markdownExts[ext] {
		return "markdown"
	}
	if plainExts[ext] {
		return "plain"
	}
	if codeExts[ext] {
		return "code"
	}
	if ext == ".pdf" {
		return "pdf"
	}
	if kind, ok := zipDocExts[ext]; ok {
		return kind
	}
	if ext == "" {
		if kind, ok := wellKnownPlainNames[base]; ok {
			return kind
		}
	} else if kind, ok := wellKnownPlainNames[base]; ok {
		return kind
	}
	return ""
}

// IsIndexable reports whether content extraction is supported for filename.
func IsIndexable(filename string) bool {
	return DetectExtractor(filename) != ""
}

// ExtractOptions supplies optional fallback hooks (such as opt-in OCR for scanned PDFs).
type ExtractOptions struct {
	FileID      int
	OCR         OCRProvider
	OCRResolver func(ctx context.Context) (OCRProvider, int64)
	MaxOCRBytes int64
}

// Extract extracts and sanitizes searchable UTF-8 text from r for the given filename.
// Unsupported, binary, encrypted, scanned, or malformed inputs degrade gracefully without panicking.
func Extract(filename string, r io.Reader) (*Result, error) {
	return ExtractWithOptions(context.Background(), filename, r, ExtractOptions{})
}

// ExtractWithOptions extracts and sanitizes searchable UTF-8 text from r with optional fallback hooks.
func ExtractWithOptions(ctx context.Context, filename string, r io.Reader, opts ExtractOptions) (*Result, error) {
	kind := DetectExtractor(filename)
	if kind == "" {
		return nil, ErrUnsupportedType
	}
	if r == nil {
		return &Result{Extractor: kind, Skipped: true, SkipReason: "empty_reader"}, nil
	}

	if kind == "pdf" {
		data, err := readBounded(r, maxPDFReadBytes)
		if err != nil {
			return nil, err
		}
		text, reason := extractPDFBytes(data)
		sanitized := SanitizeAndTruncate(text, MaxIndexedTextBytes)
		if sanitized == "" && reason == "empty_or_scanned" {
			ocrProvider := opts.OCR
			maxOCRBytes := opts.MaxOCRBytes
			if ocrProvider == nil && opts.OCRResolver != nil {
				ocrProvider, maxOCRBytes = opts.OCRResolver(ctx)
			}
			if ocrProvider != nil {
				if maxOCRBytes <= 0 {
					maxOCRBytes = DefaultOCRMaxPDFBytes
				}
				if int64(len(data)) <= maxOCRBytes {
					if ocrRes, ocrErr := ocrProvider.RecognizePDF(ctx, &OCRRequest{
						Filename: filename,
						FileID:   opts.FileID,
						Data:     data,
					}); ocrErr == nil && ocrRes != nil {
						if ocrText := SanitizeAndTruncate(ocrRes.Text, MaxIndexedTextBytes); ocrText != "" {
							return &Result{
								Text:      ocrText,
								Extractor: "pdf+ocr",
								Skipped:   false,
							}, nil
						}
					}
				}
			}
		}
		skipped := sanitized == "" && reason != ""
		return &Result{
			Text:       sanitized,
			Extractor:  kind,
			Skipped:    skipped,
			SkipReason: reason,
		}, nil
	}

	if kind == "docx" || kind == "xlsx" || kind == "pptx" || kind == "epub" || kind == "odt" {
		data, err := readBounded(r, maxZipDocReadBytes)
		if err != nil {
			return nil, err
		}
		text, reason := extractZipDocumentBytes(kind, data)
		sanitized := SanitizeAndTruncate(text, MaxIndexedTextBytes)
		skipped := sanitized == "" && reason != ""
		return &Result{
			Text:       sanitized,
			Extractor:  kind,
			Skipped:    skipped,
			SkipReason: reason,
		}, nil
	}

	data, err := readBounded(r, maxPlainReadBytes)
	if err != nil {
		return nil, err
	}
	decoded, binary := decodeTextBytes(data)
	if binary {
		return &Result{
			Extractor:  kind,
			Skipped:    true,
			SkipReason: "binary_content",
		}, nil
	}

	return &Result{
		Text:      SanitizeAndTruncate(decoded, MaxIndexedTextBytes),
		Extractor: kind,
	}, nil
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		return nil, nil
	}
	return io.ReadAll(io.LimitReader(r, limit))
}

func decodeTextBytes(data []byte) (string, bool) {
	if len(data) == 0 {
		return "", false
	}
	// Strip UTF-8 BOM if present.
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		data = data[3:]
	} else if len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF {
		return decodeUTF16(data[2:], true), false
	} else if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		return decodeUTF16(data[2:], false), false
	}

	// Reject obvious binary payloads by sampling leading bytes for NUL or excessive non-text controls.
	sampleLen := len(data)
	if sampleLen > 4096 {
		sampleLen = 4096
	}
	nulCount := 0
	ctrlCount := 0
	for i := 0; i < sampleLen; i++ {
		b := data[i]
		if b == 0 {
			nulCount++
		} else if b < 0x20 && b != '\n' && b != '\r' && b != '\t' {
			ctrlCount++
		}
	}
	if nulCount > 0 || (sampleLen > 32 && ctrlCount*10 > sampleLen) {
		return "", true
	}

	return string(data), false
}

func decodeUTF16(b []byte, bigEndian bool) string {
	n := len(b) / 2
	if n == 0 {
		return ""
	}
	u16 := make([]uint16, 0, n)
	for i := 0; i+1 < len(b); i += 2 {
		if bigEndian {
			u16 = append(u16, uint16(b[i])<<8|uint16(b[i+1]))
		} else {
			u16 = append(u16, uint16(b[i+1])<<8|uint16(b[i]))
		}
	}
	return string(utf16.Decode(u16))
}

// SanitizeAndTruncate removes invalid UTF-8 sequences and control characters,
// normalizes line breaks, and caps the result at maxBytes on a valid UTF-8 rune boundary.
func SanitizeAndTruncate(raw string, maxBytes int) string {
	if raw == "" || maxBytes <= 0 {
		return ""
	}
	valid := strings.ToValidUTF8(raw, "")
	var b strings.Builder
	b.Grow(min(len(valid), maxBytes))

	consecutiveNewlines := 0
	lastWasSpace := false
	for _, r := range valid {
		switch {
		case r == '\r':
			continue
		case r == '\n':
			if consecutiveNewlines < 2 {
				b.WriteByte('\n')
				consecutiveNewlines++
			}
			lastWasSpace = false
		case r == '\t' || r == ' ':
			if !lastWasSpace {
				b.WriteByte(' ')
				lastWasSpace = true
			}
			consecutiveNewlines = 0
		case r < 0x20 || r == 0x7F || (r >= 0x80 && r <= 0x9F) || r == unicode.ReplacementChar:
			// Drop ASCII/C1 control characters and replacement markers.
			continue
		default:
			b.WriteRune(r)
			consecutiveNewlines = 0
			lastWasSpace = false
		}
		if b.Len() >= maxBytes {
			break
		}
	}

	out := strings.TrimSpace(b.String())
	return TruncateUTF8(out, maxBytes)
}

// TruncateUTF8 truncates s so its byte length is at most maxBytes without splitting a multi-byte UTF-8 rune.
func TruncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	res := s[:cut]
	// Also guard against a valid rune whose full encoding extends past maxBytes.
	for len(res) > 0 {
		r, size := utf8.DecodeLastRuneInString(res)
		if r == utf8.RuneError && size == 1 {
			res = res[:len(res)-1]
			continue
		}
		break
	}
	return res
}
