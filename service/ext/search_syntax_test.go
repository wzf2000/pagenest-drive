package ext

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseSearchSyntax(t *testing.T) {
	t.Run("mixed structured tokens and keywords", func(t *testing.T) {
		res := ParseSearchSyntax(`attention ext:pdf,MD in:"/My Research" starred:true size:>10mb size:<500mb after:2026-01-01 before:2026-12 transformer`)
		require.Equal(t, "attention transformer", res.Keywords)
		require.Equal(t, []string{"pdf", "md"}, res.Extensions)
		require.Equal(t, "/My Research", res.PathPrefix)
		require.NotNil(t, res.Starred)
		require.True(t, *res.Starred)
		require.Equal(t, int64(10*1024*1024+1), res.MinSize)
		require.Equal(t, int64(500*1024*1024-1), res.MaxSize)
		require.Equal(t, "2026-01-01", res.After)
		require.Equal(t, "2026-12", res.Before)
		require.NotNil(t, res.ModifiedAfter)
		require.Equal(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), *res.ModifiedAfter)
		require.NotNil(t, res.ModifiedBefore)
		require.Equal(t, time.Date(2026, 12, 31, 23, 59, 59, int(time.Second-time.Nanosecond), time.UTC), *res.ModifiedBefore)
		require.True(t, res.HasFilters())
	})

	t.Run("aliases and filter-only query", func(t *testing.T) {
		res := ParseSearchSyntax("is:starred ext:.markdown in:Books size:<=500kb")
		require.Empty(t, res.Keywords)
		require.Equal(t, []string{"markdown"}, res.Extensions)
		require.Equal(t, "/Books", res.PathPrefix)
		require.NotNil(t, res.Starred)
		require.True(t, *res.Starred)
		require.Equal(t, int64(500*1024), res.MaxSize)
		require.Zero(t, res.MinSize)
	})

	t.Run("size boundary cases", func(t *testing.T) {
		z := ParseSearchSyntax("size:<1b")
		require.True(t, z.MaxSizeZero)
		require.Zero(t, z.MaxSize)

		gb := ParseSearchSyntax("size:>=2GB")
		require.Equal(t, int64(2*1024*1024*1024), gb.MinSize)

		falseStar := ParseSearchSyntax("starred:false")
		require.NotNil(t, falseStar.Starred)
		require.False(t, *falseStar.Starred)
	})

	t.Run("rejects unsafe or malformed tokens safely as keywords", func(t *testing.T) {
		res := ParseSearchSyntax(`ext:pdf;DROP in:/../etc in:/vault/secret after:2026-99-99 size:abc`)
		require.Empty(t, res.Extensions)
		require.Empty(t, res.PathPrefix)
		require.Nil(t, res.Starred)
		require.Nil(t, res.ModifiedAfter)
		require.Zero(t, res.MinSize)
		require.Zero(t, res.MaxSize)
		require.False(t, res.HasFilters())
		require.Contains(t, res.Keywords, "ext:pdf;DROP")
		require.Contains(t, res.Keywords, "in:/../etc")
		require.Contains(t, res.Keywords, "in:/vault/secret")
	})

	t.Run("supports root path filter in:/", func(t *testing.T) {
		res := ParseSearchSyntax("in:/ ext:md")
		require.Equal(t, "/", res.PathPrefix)
		require.Equal(t, []string{"md"}, res.Extensions)
	})
}
