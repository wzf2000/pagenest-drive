// Package reloadfingerprint computes the server side of the browser's
// versioned reload prefix format. It does not resolve paths, authorize users,
// or prove commit state. Call only on an already bound entity under the
// writer fence; a successful byte read is not an acknowledged write.
package reloadfingerprint

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
)

const (
	Format    = "ext-upload-reload-chain-sha256-v1"
	LeafBytes = 1024 * 1024
	// Browser Blob sizes and offsets must be exact JavaScript integers.
	maxFileBytes = 1<<53 - 1
)

var errBadExtent = errors.New("invalid reload fingerprint extent or entity")

// Prefix returns the chained SHA-256 identifier for exactly acknowledged
// bytes, bound to the upload's declared total size. It reads no suffix and
// uses a single reusable, bounded buffer. The caller owns the source lifetime.
func Prefix(ctx context.Context, source io.ReaderAt, fileBytes, acknowledgedBytes int64) (string, error) {
	if ctx == nil || source == nil || fileBytes < 0 || fileBytes > maxFileBytes ||
		acknowledgedBytes < 0 || acknowledgedBytes > fileBytes {
		return "", errBadExtent
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var seed [len(Format) + 22]byte
	copy(seed[:], Format)
	header := seed[len(Format):]
	header[0], header[1] = 0, 2 // seed, prefix domain
	binary.BigEndian.PutUint64(header[2:], uint64(fileBytes))
	binary.BigEndian.PutUint64(header[10:], uint64(acknowledgedBytes))
	binary.BigEndian.PutUint32(header[18:], LeafBytes)
	root := sha256.Sum256(seed[:])
	if acknowledgedBytes == 0 {
		return hex.EncodeToString(root[:]), nil
	}

	var step [len(Format) + 77]byte
	copy(step[:], Format)
	item := step[len(Format):]
	item[0] = 3
	buffer := make([]byte, min(int64(LeafBytes), acknowledgedBytes))
	for start := int64(0); start < acknowledgedBytes; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		length := min(int64(len(buffer)), acknowledgedBytes-start)
		n, err := source.ReadAt(buffer[:length], start)
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		if n != int(length) {
			return "", io.ErrUnexpectedEOF
		}
		leaf := sha256.Sum256(buffer[:length])
		copy(item[1:33], root[:])
		binary.BigEndian.PutUint64(item[33:], uint64(start))
		binary.BigEndian.PutUint32(item[41:], uint32(length))
		copy(item[45:], leaf[:])
		root = sha256.Sum256(step[:])
		start += length
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(root[:]), nil
}
