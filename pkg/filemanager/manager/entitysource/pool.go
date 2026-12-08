package entitysource

import (
	"io"
	"sync"
)

const copyBufferSize = 32 * 1024

var copyBufferPool = sync.Pool{
	New: func() any {
		buf := make([]byte, copyBufferSize)
		return &buf
	},
}

type writerOnly struct {
	io.Writer
}

func getCopyBuffer(maxBytes int64) (*[]byte, []byte) {
	bufPtr := copyBufferPool.Get().(*[]byte)
	buf := *bufPtr
	if maxBytes > 0 && maxBytes < int64(len(buf)) {
		return bufPtr, buf[:maxBytes]
	}
	return bufPtr, buf
}

func putCopyBuffer(bufPtr *[]byte) {
	if bufPtr != nil {
		copyBufferPool.Put(bufPtr)
	}
}

func copyNWithPool(dst io.Writer, src io.Reader, n int64) (int64, error) {
	if n <= 0 {
		return 0, nil
	}
	bufPtr, buf := getCopyBuffer(n)
	defer putCopyBuffer(bufPtr)

	written, err := io.CopyBuffer(dst, &io.LimitedReader{R: src, N: n}, buf)
	if written == n {
		return n, nil
	}
	if written < n && err == nil {
		err = io.EOF
	}
	return written, err
}
