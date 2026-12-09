package filing

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNormalizeAndMatchFileName(t *testing.T) {
	exts := NormalizeExtensions([]string{".PNG, jpg", "webp", ".png"})
	require.Equal(t, []string{"png", "jpg", "webp"}, exts)

	require.True(t, MatchFileName("Screenshot.PNG", exts, ""))
	require.False(t, MatchFileName("notes.md", exts, ""))

	// Glob matching (case-insensitive)
	require.True(t, MatchFileName("IMG_2026_01.jpg", exts, "img_*"))
	require.False(t, MatchFileName("DSC_2026_01.jpg", exts, "img_*"))

	// Substring matching
	require.True(t, MatchFileName("Q4-Invoice-Final.pdf", []string{"pdf"}, "invoice"))
	require.False(t, MatchFileName("Q4-Contract.pdf", []string{"pdf"}, "invoice"))

	// Regex matching
	require.NoError(t, ValidateNamePattern(`^receipt-[0-9]{4}`))
	require.NoError(t, ValidateNamePattern(`/^receipt-[0-9]{4}/`))
	require.Error(t, ValidateNamePattern(`/[unclosed/`))
	require.True(t, MatchFileName("Receipt-2026-ACME.pdf", []string{"pdf"}, `/^receipt-[0-9]{4}/`))
	require.False(t, MatchFileName("Receipt-abc.pdf", []string{"pdf"}, `/^receipt-[0-9]{4}/`))
}

func TestValidateAndRenderTargetTemplate(t *testing.T) {
	ts := time.Date(2026, time.December, 9, 14, 30, 0, 0, time.UTC)

	rendered, err := RenderTargetTemplate("Images/{YYYY}/{MM}/{ext}", "Hero Banner.PNG", ts)
	require.NoError(t, err)
	require.Equal(t, "Images/2026/12/png", rendered)

	renderedNoExt, err := RenderTargetTemplate("Archive/{ext}/{YYYY}-{DD}", "README", ts)
	require.NoError(t, err)
	require.Equal(t, "Archive/other/2026-09", renderedNoExt)

	for _, bad := range []string{"", "/abs/path", "trailing/", "../escape", "a/../b", `win\path`, "bad:colon", "a/b/c/d/e/f/g/h/i"} {
		require.Error(t, ValidateTargetTemplate(bad), "expected error for template %q", bad)
	}
}
