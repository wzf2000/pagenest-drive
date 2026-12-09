package extract

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestExtractMarkdownCodeAndPlain(t *testing.T) {
	cases := []struct {
		name      string
		filename  string
		input     string
		extractor string
		wantHas   []string
	}{
		{
			name:      "markdown with control chars",
			filename:  "notes.md",
			input:     "# Architecture\r\n\x01\x02Hello\tWorld\n\n\n\n中文测试段落\n",
			extractor: "markdown",
			wantHas:   []string{"# Architecture", "Hello World", "中文测试段落"},
		},
		{
			name:      "go source code",
			filename:  "main.go",
			input:     "package main\nfunc Search() string { return \"ok\" }\n",
			extractor: "code",
			wantHas:   []string{"package main", "func Search()"},
		},
		{
			name:      "json config",
			filename:  "config.json",
			input:     `{"service":"pagenest","features":["fts5","smart-views"]}`,
			extractor: "code",
			wantHas:   []string{"pagenest", "smart-views"},
		},
		{
			name:      "yaml",
			filename:  "deploy.yml",
			input:     "database:\n  engine: mariadb\n",
			extractor: "code",
			wantHas:   []string{"mariadb"},
		},
		{
			name:      "sql",
			filename:  "schema.sql",
			input:     "SELECT id, file_name FROM file_search_indexes;\n",
			extractor: "code",
			wantHas:   []string{"file_search_indexes"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Extract(tc.filename, strings.NewReader(tc.input))
			require.NoError(t, err)
			require.False(t, res.Skipped)
			require.Equal(t, tc.extractor, res.Extractor)
			require.True(t, utf8.ValidString(res.Text))
			require.NotContains(t, res.Text, "\x01")
			require.NotContains(t, res.Text, "\x02")
			for _, sub := range tc.wantHas {
				require.Contains(t, res.Text, sub)
			}
		})
	}
}

func TestExtractUTF8TruncationBoundary(t *testing.T) {
	// Fill past 512 KiB with 3-byte CJK runes ("中") so truncation could hit mid-rune if naive.
	unit := "中"
	count := (MaxIndexedTextBytes / len(unit)) + 500
	payload := strings.Repeat(unit, count)

	res, err := Extract("large.txt", strings.NewReader(payload))
	require.NoError(t, err)
	require.LessOrEqual(t, len(res.Text), MaxIndexedTextBytes)
	require.True(t, utf8.ValidString(res.Text))
	require.Greater(t, len(res.Text), MaxIndexedTextBytes-4)
}

func TestExtractBinaryAndUnsupportedDegradation(t *testing.T) {
	_, err := Extract("photo.png", bytes.NewReader([]byte{0x89, 'P', 'N', 'G'}))
	require.ErrorIs(t, err, ErrUnsupportedType)

	// Binary NUL bytes disguised as .txt should safely skip instead of indexing garbage.
	res, err := Extract("disguised.txt", bytes.NewReader([]byte("ELF\x00\x00\x00\x01\x02\x00\x00")))
	require.NoError(t, err)
	require.True(t, res.Skipped)
	require.Equal(t, "binary_content", res.SkipReason)
	require.Equal(t, "", res.Text)
}

func TestExtractPDFUncompressedFlateAndToUnicode(t *testing.T) {
	t.Run("uncompressed literal and TJ array", func(t *testing.T) {
		stream := "BT\n/F1 12 Tf\n72 720 Td\n(Hello \\(PageNest\\) ) Tj\n[(Search) -200 (Engine)] TJ\nET\n"
		pdf := buildTestPDF([][]byte{[]byte(stream)}, false, "")
		res, err := Extract("spec.pdf", bytes.NewReader(pdf))
		require.NoError(t, err)
		require.False(t, res.Skipped)
		require.Equal(t, "pdf", res.Extractor)
		require.Contains(t, res.Text, "Hello (PageNest)")
		require.Contains(t, res.Text, "Search Engine")
	})

	t.Run("flatedecode compressed stream with UTF-16BE and ToUnicode CJK", func(t *testing.T) {
		cmap := `/CIDInit /ProcSet findresource begin
begincmap
1 begincodespacerange
<0000> <FFFF>
endcodespacerange
2 beginbfchar
<0001> <4E2D>
<0002> <6587>
endbfchar
1 beginbfrange
<0003> <0004> <6D4B>
endbfrange
endcmap`
		content := "BT\n/F1 12 Tf\n<000100020003> Tj\nT*\n<FEFF005000440046> Tj\nET\n"
		pdf := buildTestPDF([][]byte{[]byte(cmap), []byte(content)}, true, "")
		res, err := Extract("chinese.pdf", bytes.NewReader(pdf))
		require.NoError(t, err)
		require.False(t, res.Skipped)
		require.Contains(t, res.Text, "中文测")
		require.Contains(t, res.Text, "PDF")
	})

	t.Run("encrypted PDF skips safely", func(t *testing.T) {
		stream := "BT (Secret) Tj ET"
		pdf := buildTestPDF([][]byte{[]byte(stream)}, false, "/Encrypt 5 0 R")
		res, err := Extract("locked.pdf", bytes.NewReader(pdf))
		require.NoError(t, err)
		require.True(t, res.Skipped)
		require.Equal(t, "encrypted", res.SkipReason)
		require.Equal(t, "", res.Text)
	})

	t.Run("scanned image-only PDF skips safely", func(t *testing.T) {
		var buf bytes.Buffer
		buf.WriteString("%PDF-1.4\n1 0 obj\n<< /Type /XObject /Subtype /Image /Filter /DCTDecode /Length 4 >>\nstream\n\xff\xd8\xff\xe0\nendstream\nendobj\n%%EOF\n")
		res, err := Extract("scan.pdf", bytes.NewReader(buf.Bytes()))
		require.NoError(t, err)
		require.True(t, res.Skipped)
		require.Equal(t, "empty_or_scanned", res.SkipReason)
		require.Equal(t, "", res.Text)
	})

	t.Run("corrupted PDF never panics", func(t *testing.T) {
		corrupt := []byte("%PDF-1.7\n1 0 obj\n<< /Filter /FlateDecode >>\nstream\nnot-valid-zlib-data\nendstream\n")
		res, err := Extract("broken.pdf", bytes.NewReader(corrupt))
		require.NoError(t, err)
		require.True(t, res.Skipped)
		require.Equal(t, "", res.Text)

		res2, err := Extract("garbage.pdf", bytes.NewReader([]byte("not a pdf at all")))
		require.NoError(t, err)
		require.True(t, res2.Skipped)
		require.Equal(t, "corrupted", res2.SkipReason)
	})

	t.Run("octal escapes and UTF-16LE BOM text", func(t *testing.T) {
		stream := "BT (A\\040B\\nC) Tj ET"
		pdf := buildTestPDF([][]byte{[]byte(stream)}, false, "")
		res, err := Extract("octal.pdf", bytes.NewReader(pdf))
		require.NoError(t, err)
		require.Contains(t, res.Text, "A B")
		require.Contains(t, res.Text, "C")

		var u16 bytes.Buffer
		u16.Write([]byte{0xFF, 0xFE})
		for _, r := range "UTF16Note" {
			_ = binary.Write(&u16, binary.LittleEndian, uint16(r))
		}
		resU16, err := Extract("utf16.txt", bytes.NewReader(u16.Bytes()))
		require.NoError(t, err)
		require.Equal(t, "UTF16Note", resU16.Text)
	})
}

func buildTestPDF(streams [][]byte, compress bool, extraTrailer string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	for idx, raw := range streams {
		payload := raw
		dictExtra := ""
		if compress {
			var zbuf bytes.Buffer
			zw := zlib.NewWriter(&zbuf)
			_, _ = zw.Write(raw)
			_ = zw.Close()
			payload = zbuf.Bytes()
			dictExtra = "/Filter /FlateDecode "
		}
		fmt.Fprintf(&buf, "%d 0 obj\n<< %s/Length %d >>\nstream\n", idx+1, dictExtra, len(payload))
		buf.Write(payload)
		buf.WriteString("\nendstream\nendobj\n")
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d %s >>\n%%%%EOF\n", len(streams)+1, extraTrailer)
	return buf.Bytes()
}
