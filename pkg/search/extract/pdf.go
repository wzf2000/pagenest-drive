package extract

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	maxPDFStreamDecompressedBytes = 2 * 1024 * 1024
	maxPDFTotalDecompressedBytes  = 8 * 1024 * 1024
	maxPDFStreamsProcessed        = 512
)

type pdfCMap map[uint32]string

type pdfStreamBlock struct {
	dict    string
	content []byte
}

func extractPDFBytes(data []byte) (out string, skipReason string) {
	defer func() {
		if r := recover(); r != nil {
			out = ""
			skipReason = "corrupted"
		}
	}()

	if len(data) < 8 {
		return "", "corrupted"
	}
	headerWindow := data
	if len(headerWindow) > 1024 {
		headerWindow = headerWindow[:1024]
	}
	if !bytes.Contains(headerWindow, []byte("%PDF-")) {
		return "", "corrupted"
	}

	rawBlocks := scanPDFStreams(data)
	if hasPDFEncryptDictionary(data, rawBlocks) {
		return "", "encrypted"
	}

	decodedStreams := make([][]byte, 0, len(rawBlocks))
	mergedCMap := make(pdfCMap)
	totalDecompressed := 0

	for i, blk := range rawBlocks {
		if i >= maxPDFStreamsProcessed {
			break
		}
		if isSkippedNonTextStream(blk.dict) {
			continue
		}
		decoded, ok := decodePDFStream(blk.dict, blk.content, maxPDFTotalDecompressedBytes-totalDecompressed)
		if !ok || len(decoded) == 0 {
			continue
		}
		totalDecompressed += len(decoded)
		if bytes.Contains(decoded, []byte("beginbfchar")) || bytes.Contains(decoded, []byte("beginbfrange")) {
			parseToUnicodeCMap(decoded, mergedCMap)
			continue
		}
		decodedStreams = append(decodedStreams, decoded)
		if totalDecompressed >= maxPDFTotalDecompressedBytes {
			break
		}
	}

	var textOut strings.Builder
	for _, streamData := range decodedStreams {
		extracted := extractTextFromContentStream(streamData, mergedCMap)
		if extracted != "" {
			if textOut.Len() > 0 {
				textOut.WriteByte('\n')
			}
			textOut.WriteString(extracted)
			if textOut.Len() >= MaxIndexedTextBytes {
				break
			}
		}
	}

	res := strings.TrimSpace(textOut.String())
	if res == "" {
		return "", "empty_or_scanned"
	}
	return res, ""
}

func hasPDFEncryptDictionary(data []byte, blocks []pdfStreamBlock) bool {
	// Inspect non-stream regions (trailer/catalog objects) for /Encrypt key so normal
	// text containing the literal word "/Encrypt" does not trigger a false positive.
	if len(blocks) == 0 {
		return containsEncryptKey(data)
	}
	// Check trailer tail (last 8 KiB) and object headers before streams.
	tailStart := len(data) - 8192
	if tailStart < 0 {
		tailStart = 0
	}
	if containsEncryptKey(data[tailStart:]) {
		return true
	}
	for _, blk := range blocks {
		if strings.Contains(blk.dict, "/Encrypt") {
			return true
		}
	}
	// Check leading catalog header before the first stream.
	firstStream := bytes.Index(data, []byte("stream"))
	if firstStream > 0 && containsEncryptKey(data[:firstStream]) {
		return true
	}
	return false
}

func containsEncryptKey(b []byte) bool {
	idx := 0
	for {
		pos := bytes.Index(b[idx:], []byte("/Encrypt"))
		if pos < 0 {
			return false
		}
		end := idx + pos + len("/Encrypt")
		if end >= len(b) {
			return true
		}
		next := b[end]
		if next == ' ' || next == '\t' || next == '\r' || next == '\n' || next == '<' || next == '[' {
			return true
		}
		idx = end
	}
}

func scanPDFStreams(data []byte) []pdfStreamBlock {
	var blocks []pdfStreamBlock
	cursor := 0
	for cursor < len(data) && len(blocks) < maxPDFStreamsProcessed {
		streamIdx := bytes.Index(data[cursor:], []byte("stream"))
		if streamIdx < 0 {
			break
		}
		absStream := cursor + streamIdx
		// Ensure "stream" is a standalone keyword, not "endstream" or part of an identifier.
		if absStream > 0 {
			prev := data[absStream-1]
			if !isPDFWhitespace(prev) && prev != '>' && prev != ']' {
				cursor = absStream + 6
				continue
			}
		}

		afterKeyword := absStream + 6
		if afterKeyword >= len(data) {
			break
		}
		var contentStart int
		switch {
		case data[afterKeyword] == '\r' && afterKeyword+1 < len(data) && data[afterKeyword+1] == '\n':
			contentStart = afterKeyword + 2
		case data[afterKeyword] == '\n' || data[afterKeyword] == '\r':
			contentStart = afterKeyword + 1
		default:
			cursor = afterKeyword
			continue
		}

		dict := extractPrecedingDict(data, absStream)

		endIdx := bytes.Index(data[contentStart:], []byte("endstream"))
		if endIdx < 0 {
			break
		}
		contentEnd := contentStart + endIdx
		for contentEnd > contentStart && (data[contentEnd-1] == '\n' || data[contentEnd-1] == '\r') {
			contentEnd--
		}

		blocks = append(blocks, pdfStreamBlock{
			dict:    dict,
			content: data[contentStart:contentEnd],
		})
		cursor = contentStart + endIdx + len("endstream")
	}
	return blocks
}

func extractPrecedingDict(data []byte, streamPos int) string {
	p := streamPos - 1
	for p >= 0 && isPDFWhitespace(data[p]) {
		p--
	}
	if p < 1 || data[p] != '>' || data[p-1] != '>' {
		return ""
	}
	depth := 0
	end := p + 1
	for i := p - 1; i >= 0; i-- {
		if i > 0 && data[i] == '>' && data[i-1] == '>' {
			depth++
			i--
			continue
		}
		if i > 0 && data[i] == '<' && data[i-1] == '<' {
			if depth == 0 {
				return string(data[i-1 : end])
			}
			depth--
			i--
		}
	}
	return ""
}

func isSkippedNonTextStream(dict string) bool {
	if dict == "" {
		return false
	}
	if strings.Contains(dict, "/Subtype/Image") || strings.Contains(dict, "/Subtype /Image") {
		return true
	}
	if strings.Contains(dict, "/DCTDecode") ||
		strings.Contains(dict, "/JPXDecode") ||
		strings.Contains(dict, "/JBIG2Decode") ||
		strings.Contains(dict, "/CCITTFaxDecode") {
		return true
	}
	// Skip embedded binary font programs while allowing ToUnicode CMaps and page streams.
	if strings.Contains(dict, "/Length1") || strings.Contains(dict, "/Subtype/Type1C") || strings.Contains(dict, "/Subtype /Type1C") {
		return true
	}
	return false
}

func decodePDFStream(dict string, raw []byte, budget int) ([]byte, bool) {
	if budget <= 0 || len(raw) == 0 {
		return nil, false
	}
	limit := min(int64(maxPDFStreamDecompressedBytes), int64(budget))
	if strings.Contains(dict, "/FlateDecode") {
		zr, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, false
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, limit))
		if err != nil && len(out) == 0 {
			return nil, false
		}
		return out, true
	}
	if strings.Contains(dict, "/Filter") {
		// Other compression filters (ASCII85/LZW) are uncommon for plain text; skip safely.
		return nil, false
	}
	if int64(len(raw)) > limit {
		return raw[:limit], true
	}
	return raw, true
}

func parseToUnicodeCMap(data []byte, dst pdfCMap) {
	src := string(data)
	parseBFCharSections(src, dst)
	parseBFRangeSections(src, dst)
}

func parseBFCharSections(src string, dst pdfCMap) {
	cursor := 0
	for {
		start := strings.Index(src[cursor:], "beginbfchar")
		if start < 0 {
			return
		}
		secStart := cursor + start + len("beginbfchar")
		end := strings.Index(src[secStart:], "endbfchar")
		if end < 0 {
			return
		}
		body := src[secStart : secStart+end]
		tokens := scanHexTokens(body)
		for i := 0; i+1 < len(tokens); i += 2 {
			code, ok := parseHexUint32(tokens[i])
			if !ok {
				continue
			}
			if decoded := decodeHexUnicode(tokens[i+1]); decoded != "" {
				dst[code] = decoded
			}
		}
		cursor = secStart + end + len("endbfchar")
	}
}

func parseBFRangeSections(src string, dst pdfCMap) {
	cursor := 0
	for {
		start := strings.Index(src[cursor:], "beginbfrange")
		if start < 0 {
			return
		}
		secStart := cursor + start + len("beginbfrange")
		end := strings.Index(src[secStart:], "endbfrange")
		if end < 0 {
			return
		}
		body := src[secStart : secStart+end]
		i := 0
		for i < len(body) {
			for i < len(body) && isPDFWhitespace(body[i]) {
				i++
			}
			if i >= len(body) {
				break
			}
			loHex, next, ok := readNextHexToken(body, i)
			if !ok {
				i++
				continue
			}
			hiHex, next, ok := readNextHexToken(body, next)
			if !ok {
				break
			}
			loCode, ok1 := parseHexUint32(loHex)
			hiCode, ok2 := parseHexUint32(hiHex)
			if !ok1 || !ok2 || hiCode < loCode || hiCode-loCode > 4096 {
				i = next
				continue
			}
			for next < len(body) && isPDFWhitespace(body[next]) {
				next++
			}
			if next < len(body) && body[next] == '[' {
				arrEnd := strings.IndexByte(body[next:], ']')
				if arrEnd < 0 {
					break
				}
				items := scanHexTokens(body[next+1 : next+arrEnd])
				for offset := uint32(0); offset <= hiCode-loCode && int(offset) < len(items); offset++ {
					if decoded := decodeHexUnicode(items[offset]); decoded != "" {
						dst[loCode+offset] = decoded
					}
				}
				i = next + arrEnd + 1
				continue
			}
			dstHex, next2, ok := readNextHexToken(body, next)
			if !ok {
				i = next
				continue
			}
			baseRunes := []rune(decodeHexUnicode(dstHex))
			if len(baseRunes) > 0 {
				lastIdx := len(baseRunes) - 1
				for offset := uint32(0); offset <= hiCode-loCode; offset++ {
					cp := append([]rune(nil), baseRunes...)
					cp[lastIdx] += rune(offset)
					dst[loCode+offset] = string(cp)
				}
			}
			i = next2
		}
		cursor = secStart + end + len("endbfrange")
	}
}

func scanHexTokens(s string) []string {
	var res []string
	i := 0
	for i < len(s) {
		tok, next, ok := readNextHexToken(s, i)
		if !ok {
			break
		}
		res = append(res, tok)
		i = next
	}
	return res
}

func readNextHexToken(s string, pos int) (string, int, bool) {
	start := strings.IndexByte(s[pos:], '<')
	if start < 0 {
		return "", len(s), false
	}
	absStart := pos + start + 1
	end := strings.IndexByte(s[absStart:], '>')
	if end < 0 {
		return "", len(s), false
	}
	return s[absStart : absStart+end], absStart + end + 1, true
}

func parseHexUint32(h string) (uint32, bool) {
	cleaned := strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			return r
		}
		return -1
	}, h)
	if cleaned == "" || len(cleaned) > 8 {
		return 0, false
	}
	v, err := strconv.ParseUint(cleaned, 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

func decodeHexUnicode(h string) string {
	b := parseHexBytes(h)
	if len(b) == 0 {
		return ""
	}
	if len(b)%2 == 0 {
		u16 := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			u16 = append(u16, binary.BigEndian.Uint16(b[i:i+2]))
		}
		return string(utf16.Decode(u16))
	}
	return decodePDFTextBytes(b, nil)
}

func parseHexBytes(h string) []byte {
	var clean strings.Builder
	for i := 0; i < len(h); i++ {
		c := h[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			clean.WriteByte(c)
		}
	}
	s := clean.String()
	if s == "" {
		return nil
	}
	if len(s)%2 == 1 {
		s += "0"
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil
	}
	return b
}

type pdfTokenKind int

const (
	tokWord pdfTokenKind = iota
	tokLiteral
	tokHex
	tokArray
)

type pdfToken struct {
	kind  pdfTokenKind
	text  string
	raw   []byte
	items []pdfToken
}

func extractTextFromContentStream(stream []byte, cmap pdfCMap) string {
	var out strings.Builder
	inTextBlock := false
	var operands []pdfToken

	i := 0
	n := len(stream)

	emitText := func(s string) {
		if s == "" {
			return
		}
		out.WriteString(s)
	}
	emitSpaceIfNeeded := func() {
		if out.Len() == 0 {
			return
		}
		s := out.String()
		last := s[len(s)-1]
		if last != ' ' && last != '\n' && last != '\t' {
			out.WriteByte(' ')
		}
	}
	emitNewlineIfNeeded := func() {
		if out.Len() == 0 {
			return
		}
		s := out.String()
		if s[len(s)-1] != '\n' {
			out.WriteByte('\n')
		}
	}

	for i < n {
		c := stream[i]
		if isPDFWhitespace(c) {
			i++
			continue
		}
		if c == '%' {
			for i < n && stream[i] != '\n' && stream[i] != '\r' {
				i++
			}
			continue
		}
		if c == '(' {
			lit, next := readPDFLiteralString(stream, i)
			operands = append(operands, pdfToken{kind: tokLiteral, raw: lit})
			i = next
			continue
		}
		if c == '<' {
			if i+1 < n && stream[i+1] == '<' {
				i += 2
				continue
			}
			end := bytes.IndexByte(stream[i+1:], '>')
			if end < 0 {
				break
			}
			hb := parseHexBytes(string(stream[i+1 : i+1+end]))
			operands = append(operands, pdfToken{kind: tokHex, raw: hb})
			i = i + 1 + end + 1
			continue
		}
		if c == '>' {
			if i+1 < n && stream[i+1] == '>' {
				i += 2
				continue
			}
			i++
			continue
		}
		if c == '[' {
			arr, next := readPDFArray(stream, i)
			operands = append(operands, pdfToken{kind: tokArray, items: arr})
			i = next
			continue
		}
		if c == '/' {
			start := i
			i++
			for i < n && !isPDFDelimiterOrSpace(stream[i]) {
				i++
			}
			operands = append(operands, pdfToken{kind: tokWord, text: string(stream[start:i])})
			continue
		}

		// Regular word/number/operator.
		start := i
		for i < n && !isPDFDelimiterOrSpace(stream[i]) {
			i++
		}
		word := string(stream[start:i])
		switch word {
		case "BT":
			inTextBlock = true
			operands = operands[:0]
		case "ET":
			if inTextBlock {
				emitNewlineIfNeeded()
			}
			inTextBlock = false
			operands = operands[:0]
		case "T*":
			if inTextBlock {
				emitNewlineIfNeeded()
			}
			operands = operands[:0]
		case "Td", "TD":
			if inTextBlock && len(operands) >= 2 {
				dy, _ := strconv.ParseFloat(operands[len(operands)-1].text, 64)
				dx, _ := strconv.ParseFloat(operands[len(operands)-2].text, 64)
				if dy != 0 {
					emitNewlineIfNeeded()
				} else if dx > 2 {
					emitSpaceIfNeeded()
				}
			}
			operands = operands[:0]
		case "Tm":
			if inTextBlock {
				emitSpaceIfNeeded()
			}
			operands = operands[:0]
		case "Tj":
			if inTextBlock && len(operands) >= 1 {
				emitText(decodeTokenText(operands[len(operands)-1], cmap))
			}
			operands = operands[:0]
		case "'":
			if inTextBlock && len(operands) >= 1 {
				emitNewlineIfNeeded()
				emitText(decodeTokenText(operands[len(operands)-1], cmap))
			}
			operands = operands[:0]
		case `"`:
			if inTextBlock && len(operands) >= 1 {
				emitNewlineIfNeeded()
				emitText(decodeTokenText(operands[len(operands)-1], cmap))
			}
			operands = operands[:0]
		case "TJ":
			if inTextBlock && len(operands) >= 1 && operands[len(operands)-1].kind == tokArray {
				for _, item := range operands[len(operands)-1].items {
					switch item.kind {
					case tokLiteral, tokHex:
						emitText(decodeTokenText(item, cmap))
					case tokWord:
						if adj, err := strconv.ParseFloat(item.text, 64); err == nil && adj <= -120 {
							emitSpaceIfNeeded()
						}
					}
				}
			}
			operands = operands[:0]
		default:
			if isPDFNumber(word) || word == "true" || word == "false" || word == "null" {
				if len(operands) < 64 {
					operands = append(operands, pdfToken{kind: tokWord, text: word})
				}
			} else {
				operands = operands[:0]
			}
		}
	}

	return strings.TrimSpace(out.String())
}

func readPDFLiteralString(stream []byte, start int) ([]byte, int) {
	var buf []byte
	depth := 1
	i := start + 1
	n := len(stream)
	for i < n && depth > 0 {
		c := stream[i]
		if c == '\\' && i+1 < n {
			next := stream[i+1]
			switch next {
			case 'n':
				buf = append(buf, '\n')
				i += 2
			case 'r':
				buf = append(buf, '\r')
				i += 2
			case 't':
				buf = append(buf, '\t')
				i += 2
			case 'b':
				buf = append(buf, '\b')
				i += 2
			case 'f':
				buf = append(buf, '\f')
				i += 2
			case '(', ')', '\\':
				buf = append(buf, next)
				i += 2
			case '\r':
				if i+2 < n && stream[i+2] == '\n' {
					i += 3
				} else {
					i += 2
				}
			case '\n':
				i += 2
			default:
				if next >= '0' && next <= '7' {
					octEnd := i + 2
					for octEnd < n && octEnd < i+4 && stream[octEnd] >= '0' && stream[octEnd] <= '7' {
						octEnd++
					}
					v, _ := strconv.ParseUint(string(stream[i+1:octEnd]), 8, 8)
					buf = append(buf, byte(v))
					i = octEnd
				} else {
					buf = append(buf, next)
					i += 2
				}
			}
			continue
		}
		if c == '(' {
			depth++
			buf = append(buf, c)
			i++
			continue
		}
		if c == ')' {
			depth--
			if depth == 0 {
				return buf, i + 1
			}
			buf = append(buf, c)
			i++
			continue
		}
		buf = append(buf, c)
		i++
	}
	return buf, i
}

func readPDFArray(stream []byte, start int) ([]pdfToken, int) {
	var items []pdfToken
	i := start + 1
	n := len(stream)
	for i < n {
		c := stream[i]
		if isPDFWhitespace(c) {
			i++
			continue
		}
		if c == ']' {
			return items, i + 1
		}
		if c == '(' {
			lit, next := readPDFLiteralString(stream, i)
			items = append(items, pdfToken{kind: tokLiteral, raw: lit})
			i = next
			continue
		}
		if c == '<' {
			end := bytes.IndexByte(stream[i+1:], '>')
			if end < 0 {
				return items, n
			}
			hb := parseHexBytes(string(stream[i+1 : i+1+end]))
			items = append(items, pdfToken{kind: tokHex, raw: hb})
			i = i + 1 + end + 1
			continue
		}
		wordStart := i
		for i < n && !isPDFDelimiterOrSpace(stream[i]) {
			i++
		}
		if i > wordStart {
			items = append(items, pdfToken{kind: tokWord, text: string(stream[wordStart:i])})
		} else {
			i++
		}
	}
	return items, i
}

func decodeTokenText(tok pdfToken, cmap pdfCMap) string {
	if len(tok.raw) == 0 {
		return ""
	}
	if tok.kind == tokHex {
		return decodePDFTextBytes(tok.raw, cmap)
	}
	return decodePDFTextBytes(tok.raw, nil)
}

func decodePDFTextBytes(raw []byte, cmap pdfCMap) string {
	if len(raw) == 0 {
		return ""
	}
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		return decodeUTF16(raw[2:], true)
	}
	if len(cmap) > 0 {
		if len(raw)%2 == 0 {
			var b strings.Builder
			matchedAny := false
			for i := 0; i+1 < len(raw); i += 2 {
				code := uint32(raw[i])<<8 | uint32(raw[i+1])
				if s, ok := cmap[code]; ok {
					b.WriteString(s)
					matchedAny = true
				}
			}
			if matchedAny {
				return b.String()
			}
		}
		var b1 strings.Builder
		matchedSingle := false
		for _, ch := range raw {
			if s, ok := cmap[uint32(ch)]; ok {
				b1.WriteString(s)
				matchedSingle = true
			}
		}
		if matchedSingle {
			return b1.String()
		}
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	// Fallback: interpret WinAnsi / Latin-1 single bytes cleanly.
	var b strings.Builder
	b.Grow(len(raw))
	for _, ch := range raw {
		if ch >= 0x20 || ch == '\n' || ch == '\t' {
			b.WriteRune(rune(ch))
		}
	}
	return b.String()
}

func isPDFWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == 0x00
}

func isPDFDelimiterOrSpace(c byte) bool {
	if isPDFWhitespace(c) {
		return true
	}
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	default:
		return false
	}
}

func isPDFNumber(s string) bool {
	if s == "" {
		return false
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}
