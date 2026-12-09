package extract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"html"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
)

const (
	maxZipDocReadBytes        = 24 * 1024 * 1024
	maxZipEntriesScanned      = 512
	maxZipEntryUncompressed   = 4 * 1024 * 1024
	maxZipTotalUncompressed   = 16 * 1024 * 1024
	zipTextCollectionCapBytes = MaxIndexedTextBytes + 64*1024
)

func extractZipDocumentBytes(kind string, data []byte) (string, string) {
	if len(data) == 0 {
		return "", "empty"
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", "corrupted"
	}

	switch kind {
	case "docx":
		return extractDOCX(zr)
	case "xlsx":
		return extractXLSX(zr)
	case "pptx":
		return extractPPTX(zr)
	case "epub":
		return extractEPUB(zr)
	case "odt":
		return extractODT(zr)
	default:
		return "", "unsupported"
	}
}

func readZipEntryBounded(f *zip.File, budget *int64) ([]byte, error) {
	if budget != nil && *budget <= 0 {
		return nil, io.EOF
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	limit := int64(maxZipEntryUncompressed)
	if budget != nil && *budget < limit {
		limit = *budget
	}
	data, err := io.ReadAll(io.LimitReader(rc, limit))
	if budget != nil {
		*budget -= int64(len(data))
	}
	return data, err
}

func extractDOCX(zr *zip.Reader) (string, string) {
	var targets []*zip.File
	for _, f := range zr.File {
		name := strings.ToLower(path.Clean(f.Name))
		if name == "word/document.xml" ||
			name == "word/footnotes.xml" ||
			name == "word/endnotes.xml" ||
			(strings.HasPrefix(name, "word/header") && strings.HasSuffix(name, ".xml")) ||
			(strings.HasPrefix(name, "word/footer") && strings.HasSuffix(name, ".xml")) {
			targets = append(targets, f)
		}
	}
	if len(targets) == 0 {
		return "", "empty_document"
	}
	sort.Slice(targets, func(i, j int) bool {
		// Prioritize word/document.xml first, then headers, footnotes, footers.
		ri := docxEntryRank(strings.ToLower(targets[i].Name))
		rj := docxEntryRank(strings.ToLower(targets[j].Name))
		if ri != rj {
			return ri < rj
		}
		return naturalLess(targets[i].Name, targets[j].Name)
	})

	budget := int64(maxZipTotalUncompressed)
	var out strings.Builder
	for i, f := range targets {
		if i >= maxZipEntriesScanned || out.Len() >= zipTextCollectionCapBytes {
			break
		}
		raw, err := readZipEntryBounded(f, &budget)
		if err != nil || len(raw) == 0 {
			continue
		}
		extractWordprocessingML(raw, &out, zipTextCollectionCapBytes)
		out.WriteByte('\n')
	}
	text := strings.TrimSpace(out.String())
	if text == "" {
		return "", "empty_document"
	}
	return text, ""
}

func docxEntryRank(name string) int {
	switch {
	case name == "word/document.xml":
		return 0
	case strings.HasPrefix(name, "word/header"):
		return 1
	case name == "word/footnotes.xml":
		return 2
	case name == "word/endnotes.xml":
		return 3
	default:
		return 4
	}
}

func extractWordprocessingML(raw []byte, out *strings.Builder, maxLen int) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	inText := false
	for out.Len() < maxLen {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t", "instrText":
				inText = true
			case "tab":
				out.WriteByte('\t')
			case "br", "cr":
				out.WriteByte('\n')
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t", "instrText":
				inText = false
			case "p", "tr":
				out.WriteByte('\n')
			case "tc":
				out.WriteByte('\t')
			}
		case xml.CharData:
			if inText {
				out.Write(t)
			}
		}
	}
}

func extractXLSX(zr *zip.Reader) (string, string) {
	var sharedFile *zip.File
	var sheets []*zip.File
	for _, f := range zr.File {
		name := strings.ToLower(path.Clean(f.Name))
		if name == "xl/sharedstrings.xml" {
			sharedFile = f
		} else if strings.HasPrefix(name, "xl/worksheets/sheet") && strings.HasSuffix(name, ".xml") {
			sheets = append(sheets, f)
		}
	}
	if sharedFile == nil && len(sheets) == 0 {
		return "", "empty_document"
	}

	budget := int64(maxZipTotalUncompressed)
	var sharedStrings []string
	if sharedFile != nil {
		if raw, err := readZipEntryBounded(sharedFile, &budget); err == nil {
			sharedStrings = parseXLSXSharedStrings(raw)
		}
	}

	sort.Slice(sheets, func(i, j int) bool {
		return naturalLess(sheets[i].Name, sheets[j].Name)
	})

	var out strings.Builder
	for i, f := range sheets {
		if i >= maxZipEntriesScanned || out.Len() >= zipTextCollectionCapBytes {
			break
		}
		raw, err := readZipEntryBounded(f, &budget)
		if err != nil || len(raw) == 0 {
			continue
		}
		extractXLSXWorksheet(raw, sharedStrings, &out, zipTextCollectionCapBytes)
		out.WriteByte('\n')
	}

	// Fallback: if workbook has shared strings but no parsed sheet text, emit shared strings.
	if strings.TrimSpace(out.String()) == "" && len(sharedStrings) > 0 {
		for _, s := range sharedStrings {
			if out.Len() >= zipTextCollectionCapBytes {
				break
			}
			out.WriteString(s)
			out.WriteByte('\n')
		}
	}

	text := strings.TrimSpace(out.String())
	if text == "" {
		return "", "empty_document"
	}
	return text, ""
}

func parseXLSXSharedStrings(raw []byte) []string {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var res []string
	var cur strings.Builder
	inSI := false
	inT := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				if inSI {
					inT = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "si":
				if inSI {
					res = append(res, cur.String())
					inSI = false
				}
			}
		case xml.CharData:
			if inSI && inT {
				cur.Write(t)
			}
		}
	}
	return res
}

func extractXLSXWorksheet(raw []byte, shared []string, out *strings.Builder, maxLen int) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	cellType := ""
	inV := false
	inT := false
	var valBuf strings.Builder
	rowHasCell := false

	for out.Len() < maxLen {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				rowHasCell = false
			case "c":
				cellType = ""
				for _, attr := range t.Attr {
					if attr.Name.Local == "t" {
						cellType = attr.Value
						break
					}
				}
			case "v":
				inV = true
				valBuf.Reset()
			case "t":
				inT = true
				valBuf.Reset()
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				if inV {
					inV = false
					rawVal := strings.TrimSpace(valBuf.String())
					if rawVal != "" {
						resolved := rawVal
						if cellType == "s" {
							if idx, err := strconv.Atoi(rawVal); err == nil && idx >= 0 && idx < len(shared) {
								resolved = shared[idx]
							}
						}
						if rowHasCell {
							out.WriteByte('\t')
						}
						out.WriteString(resolved)
						rowHasCell = true
					}
				}
			case "t":
				if inT {
					inT = false
					txt := strings.TrimSpace(valBuf.String())
					if txt != "" {
						if rowHasCell {
							out.WriteByte('\t')
						}
						out.WriteString(txt)
						rowHasCell = true
					}
				}
			case "row":
				if rowHasCell {
					out.WriteByte('\n')
				}
			}
		case xml.CharData:
			if inV || inT {
				valBuf.Write(t)
			}
		}
	}
}

func extractPPTX(zr *zip.Reader) (string, string) {
	var slides []*zip.File
	var notes []*zip.File
	for _, f := range zr.File {
		name := strings.ToLower(path.Clean(f.Name))
		if strings.HasPrefix(name, "ppt/slides/slide") && strings.HasSuffix(name, ".xml") {
			slides = append(slides, f)
		} else if strings.HasPrefix(name, "ppt/notesslides/notesslide") && strings.HasSuffix(name, ".xml") {
			notes = append(notes, f)
		}
	}
	if len(slides) == 0 && len(notes) == 0 {
		return "", "empty_document"
	}
	sort.Slice(slides, func(i, j int) bool { return naturalLess(slides[i].Name, slides[j].Name) })
	sort.Slice(notes, func(i, j int) bool { return naturalLess(notes[i].Name, notes[j].Name) })
	targets := append(slides, notes...)

	budget := int64(maxZipTotalUncompressed)
	var out strings.Builder
	for i, f := range targets {
		if i >= maxZipEntriesScanned || out.Len() >= zipTextCollectionCapBytes {
			break
		}
		raw, err := readZipEntryBounded(f, &budget)
		if err != nil || len(raw) == 0 {
			continue
		}
		extractDrawingMLText(raw, &out, zipTextCollectionCapBytes)
		out.WriteByte('\n')
	}
	text := strings.TrimSpace(out.String())
	if text == "" {
		return "", "empty_document"
	}
	return text, ""
}

func extractDrawingMLText(raw []byte, out *strings.Builder, maxLen int) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	inT := false
	for out.Len() < maxLen {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inT = true
			case "br":
				out.WriteByte('\n')
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "p":
				out.WriteByte('\n')
			}
		case xml.CharData:
			if inT {
				out.Write(t)
			}
		}
	}
}

func extractEPUB(zr *zip.Reader) (string, string) {
	byPath := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		clean := strings.TrimPrefix(path.Clean(f.Name), "/")
		byPath[clean] = f
		byPath[strings.ToLower(clean)] = f
	}

	budget := int64(maxZipTotalUncompressed)
	ordered := resolveEPUBSpineFiles(zr, byPath, &budget)
	if len(ordered) == 0 {
		return "", "empty_document"
	}

	var out strings.Builder
	for i, f := range ordered {
		if i >= maxZipEntriesScanned || out.Len() >= zipTextCollectionCapBytes {
			break
		}
		raw, err := readZipEntryBounded(f, &budget)
		if err != nil || len(raw) == 0 {
			continue
		}
		extractXHTMLText(raw, &out, zipTextCollectionCapBytes)
		out.WriteByte('\n')
	}
	text := strings.TrimSpace(out.String())
	if text == "" {
		return "", "empty_document"
	}
	return text, ""
}

func resolveEPUBSpineFiles(zr *zip.Reader, byPath map[string]*zip.File, budget *int64) []*zip.File {
	var ordered []*zip.File
	seen := make(map[string]bool)

	if container, ok := byPath["meta-inf/container.xml"]; ok {
		if raw, err := readZipEntryBounded(container, budget); err == nil {
			opfPath := parseEPUBRootfilePath(raw)
			if opfPath != "" {
				opfClean := strings.TrimPrefix(path.Clean(opfPath), "/")
				if opfFile, ok := byPath[opfClean]; ok || byPath[strings.ToLower(opfClean)] != nil {
					if opfFile == nil {
						opfFile = byPath[strings.ToLower(opfClean)]
					}
					if opfRaw, err := readZipEntryBounded(opfFile, budget); err == nil {
						opfDir := path.Dir(opfClean)
						for _, href := range parseOPFSpineHrefs(opfRaw) {
							full := href
							if opfDir != "." && opfDir != "" {
								full = path.Join(opfDir, href)
							}
							full = strings.TrimPrefix(path.Clean(full), "/")
							target := byPath[full]
							if target == nil {
								target = byPath[strings.ToLower(full)]
							}
							if target != nil && !seen[target.Name] {
								seen[target.Name] = true
								ordered = append(ordered, target)
							}
						}
					}
				}
			}
		}
	}

	if len(ordered) > 0 {
		return ordered
	}

	// Fallback: sorted XHTML/HTML entries.
	for _, f := range zr.File {
		ext := strings.ToLower(path.Ext(f.Name))
		if ext == ".xhtml" || ext == ".html" || ext == ".htm" {
			ordered = append(ordered, f)
		}
	}
	sort.Slice(ordered, func(i, j int) bool { return naturalLess(ordered[i].Name, ordered[j].Name) })
	return ordered
}

func parseEPUBRootfilePath(raw []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "rootfile" {
			for _, attr := range se.Attr {
				if attr.Name.Local == "full-path" && strings.TrimSpace(attr.Value) != "" {
					return strings.TrimSpace(attr.Value)
				}
			}
		}
	}
	return ""
}

func parseOPFSpineHrefs(raw []byte) []string {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	manifest := make(map[string]string)
	var spineIDs []string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "item":
			var id, href string
			for _, attr := range se.Attr {
				switch attr.Name.Local {
				case "id":
					id = attr.Value
				case "href":
					href = attr.Value
				}
			}
			if id != "" && href != "" {
				manifest[id] = href
			}
		case "itemref":
			for _, attr := range se.Attr {
				if attr.Name.Local == "idref" && attr.Value != "" {
					spineIDs = append(spineIDs, attr.Value)
				}
			}
		}
	}
	var hrefs []string
	for _, id := range spineIDs {
		if href, ok := manifest[id]; ok {
			hrefs = append(hrefs, href)
		}
	}
	return hrefs
}

func extractXHTMLText(raw []byte, out *strings.Builder, maxLen int) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false
	dec.AutoClose = xml.HTMLAutoClose
	dec.Entity = xml.HTMLEntity

	skipDepth := 0
	for out.Len() < maxLen {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if name == "script" || name == "style" || name == "head" || name == "noscript" {
				skipDepth++
				continue
			}
			if skipDepth == 0 && (name == "br" || name == "hr") {
				out.WriteByte('\n')
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			if name == "script" || name == "style" || name == "head" || name == "noscript" {
				if skipDepth > 0 {
					skipDepth--
				}
				continue
			}
			if skipDepth == 0 && isBlockHTMLTag(name) {
				out.WriteByte('\n')
			}
		case xml.CharData:
			if skipDepth == 0 {
				chunk := html.UnescapeString(string(t))
				if strings.TrimSpace(chunk) != "" {
					out.WriteString(chunk)
					out.WriteByte(' ')
				}
			}
		}
	}
}

func isBlockHTMLTag(tag string) bool {
	switch tag {
	case "p", "div", "section", "article", "h1", "h2", "h3", "h4", "h5", "h6",
		"li", "tr", "blockquote", "pre", "dt", "dd", "header", "footer":
		return true
	default:
		return false
	}
}

func extractODT(zr *zip.Reader) (string, string) {
	var contentFile *zip.File
	for _, f := range zr.File {
		if strings.ToLower(path.Clean(f.Name)) == "content.xml" {
			contentFile = f
			break
		}
	}
	if contentFile == nil {
		return "", "empty_document"
	}

	budget := int64(maxZipTotalUncompressed)
	raw, err := readZipEntryBounded(contentFile, &budget)
	if err != nil || len(raw) == 0 {
		return "", "empty_document"
	}

	dec := xml.NewDecoder(bytes.NewReader(raw))
	var out strings.Builder
	inTextBody := false
	for out.Len() < zipTextCollectionCapBytes {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "text":
				inTextBody = true
			case "tab":
				if inTextBody {
					out.WriteByte('\t')
				}
			case "line-break":
				if inTextBody {
					out.WriteByte('\n')
				}
			case "s":
				if inTextBody {
					out.WriteByte(' ')
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "text":
				inTextBody = false
			case "p", "h", "list-item", "table-row":
				if inTextBody {
					out.WriteByte('\n')
				}
			case "table-cell":
				if inTextBody {
					out.WriteByte('\t')
				}
			}
		case xml.CharData:
			if inTextBody {
				out.Write(t)
			}
		}
	}
	text := strings.TrimSpace(out.String())
	if text == "" {
		return "", "empty_document"
	}
	return text, ""
}

// naturalLess sorts filenames like slide2.xml before slide10.xml.
func naturalLess(a, b string) bool {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		da := a[ia] >= '0' && a[ia] <= '9'
		db := b[ib] >= '0' && b[ib] <= '9'
		if da && db {
			ja, jb := ia, ib
			for ja < len(a) && a[ja] >= '0' && a[ja] <= '9' {
				ja++
			}
			for jb < len(b) && b[jb] >= '0' && b[jb] <= '9' {
				jb++
			}
			na, _ := strconv.Atoi(a[ia:ja])
			nb, _ := strconv.Atoi(b[ib:jb])
			if na != nb {
				return na < nb
			}
			ia, ib = ja, jb
			continue
		}
		if a[ia] != b[ib] {
			return a[ia] < b[ib]
		}
		ia++
		ib++
	}
	return len(a) < len(b)
}
