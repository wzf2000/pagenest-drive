package reloadfingerprint

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

func vector() []byte {
	return bytes.Join([][]byte{
		bytes.Repeat([]byte{0xa1}, LeafBytes),
		bytes.Repeat([]byte{0xb2}, LeafBytes),
		bytes.Repeat([]byte{0xc3}, 79),
	}, nil)
}

// These are the exact prefixes from the browser/Node WebCrypto vectors.
func TestBrowserCompatibility(t *testing.T) {
	input := vector()
	cases := []struct {
		bytes  []byte
		prefix int64
		hex    string
	}{
		{nil, 0, "b504e7ddafb78be116ff0526a580281b2abab7b5c58dedbea1ddf0a4839e18aa"},
		{input, 0, "3dd5c3fbbf62b91fa185cb5b319962be59b68931a9587b04fa1f49be340f10a6"},
		{input, LeafBytes, "f94827063c628a4950b7a6099eee2054629aa410578983a84cea421c55ec18a1"},
		{input, LeafBytes + 9, "a64988afe126df49fb738b190f8e3a8079fb2e460f20eed16f0dcd5daab70d79"},
		{input, int64(len(input)), "e24e6a6100b5ef62cb23ebdf2c3093c4423d05b26acfc3b2f844cb35e5962903"},
	}
	for _, tc := range cases {
		got, err := Prefix(context.Background(), bytes.NewReader(tc.bytes), int64(len(tc.bytes)), tc.prefix)
		if err != nil || got != tc.hex {
			t.Fatalf("prefix %d of %d: got %q %v", tc.prefix, len(tc.bytes), got, err)
		}
	}
}

type readerAtFunc func([]byte, int64) (int, error)

func (read readerAtFunc) ReadAt(p []byte, offset int64) (int, error) {
	return read(p, offset)
}

func TestDoesNotReadPastAcknowledgedBytes(t *testing.T) {
	input := vector()
	acknowledged := int64(LeafBytes + 9)
	base := bytes.NewReader(input)
	var expected int64
	calls := 0
	tracked := readerAtFunc(func(p []byte, offset int64) (int, error) {
		calls++
		if offset != expected || len(p) > LeafBytes || offset+int64(len(p)) > acknowledged {
			t.Fatalf("unexpected read length %d at offset %d", len(p), offset)
		}
		expected += int64(len(p))
		return base.ReadAt(p, offset)
	})
	got, err := Prefix(context.Background(), tracked, int64(len(input)), acknowledged)
	if err != nil || calls != 2 || expected != acknowledged {
		t.Fatalf("prefix read amounts differ: %d, %d, %v", calls, expected, err)
	}
	otherDeclaredSize, err := Prefix(context.Background(), base, int64(len(input))+1, acknowledged)
	if err != nil || got == otherDeclaredSize {
		t.Fatal("the prefix must bind the declared total")
	}
	input[acknowledged+1] ^= 1
	afterSuffix, err := Prefix(context.Background(), base, int64(len(input)), acknowledged)
	if err != nil || afterSuffix != got {
		t.Fatal("bytes outside the prefix influenced the prefix proof")
	}
	input[acknowledged-1] ^= 1
	afterPrefix, err := Prefix(context.Background(), base, int64(len(input)), acknowledged)
	if err != nil || afterPrefix == got {
		t.Fatal("an edited acknowledged byte must change the proof")
	}
}

func TestRejectsBadExtentShortReadsAndCancellation(t *testing.T) {
	input := bytes.NewReader([]byte{1})
	for _, tc := range [][2]int64{{-1, 0}, {0, 1}, {2, -1}, {1 << 53, 0}} {
		if got, err := Prefix(context.Background(), input, tc[0], tc[1]); got != "" || !errors.Is(err, errBadExtent) {
			t.Fatalf("invalid extent yielded %q, %v", got, err)
		}
	}
	if got, err := Prefix(context.Background(), input, 2, 2); got != "" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short read yielded %q, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	cancelled := readerAtFunc(func(p []byte, _ int64) (int, error) {
		calls++
		cancel()
		return len(p), nil
	})
	if got, err := Prefix(ctx, cancelled, LeafBytes+1, LeafBytes+1); got != "" || calls != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation yielded %q, %v after %d reads", got, err, calls)
	}
}
