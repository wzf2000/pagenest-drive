//go:build linux && go1.24

package reloadobject

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/cloudreve/Cloudreve/v4/internal/reloadlocalio"
	"golang.org/x/sys/unix"
)

// A retained transfer compares both names and the opened payload. Change
// timestamps are not part of the durable committed identity, but they must
// stay stable while an admitted read-only prefix is checked.
type retainedStamp struct {
	identity FileIdentity
	uid, gid uint32
	mtime    unix.Timespec
	ctime    unix.Timespec
}

func (a *anchored) payloadStamp(fd int) (retainedStamp, error) {
	var st unix.Stat_t
	err := unix.Fstat(fd, &st)
	if err != nil || st.Mode != unix.S_IFREG|0600 || st.Uid != uint32(unix.Geteuid()) || st.Nlink != 1 ||
		uint64(st.Dev) != a.storage.id.Device || st.Ino == 0 || st.Size < 0 || st.Size > maxObjectSize {
		return retainedStamp{}, errors.Join(ErrObjectIdentity, err)
	}
	return retainedStamp{identity: FileIdentity{Device: uint64(st.Dev), Inode: uint64(st.Ino), Size: st.Size},
		uid: st.Uid, gid: st.Gid, mtime: st.Mtim, ctime: st.Ctim}, nil
}

func (a *anchored) boundPayload(fd int) (retainedStamp, error) {
	live, cold, err := a.pair()
	if err != nil {
		return retainedStamp{}, err
	}
	defer live.close()
	defer cold.close()
	if cold.present() {
		return retainedStamp{}, ErrQuarantine
	}
	if !live.present() {
		return retainedStamp{}, ErrObjectIdentity
	}
	held, err := a.payloadStamp(fd)
	if err != nil {
		return retainedStamp{}, err
	}
	named, err := a.payloadStamp(live.fd)
	if err != nil {
		return retainedStamp{}, err
	}
	if held != named || held.identity != live.identity {
		return retainedStamp{}, ErrObjectIdentity
	}
	return held, nil
}

func (a *anchored) openPayload(flags uint64) (*os.File, error) {
	how := unix.OpenHow{Flags: flags | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_NOCTTY | unix.O_LARGEFILE,
		Resolve: underRoot}
	if flags&unix.O_CREAT != 0 {
		how.Mode = 0600
	}
	for {
		fd, err := unix.Openat2(a.ns, a.live, &how)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, errors.Join(ErrObjectIdentity, err)
		}
		file := os.NewFile(uintptr(fd), a.live)
		if file == nil {
			_ = unix.Close(fd)
			return nil, ErrObjectIdentity
		}
		return file, nil
	}
}

// preparePayload runs under the short namespace lock and pairs an ordinary
// descriptor to the already checked exact name. Creation never replaces an
// existing file, and append never creates a missing precursor.
func (a *anchored) preparePayload(expected int64, flags uint64) (*os.File, retainedStamp, error) {
	live, cold, err := a.pair()
	if err != nil {
		return nil, retainedStamp{}, err
	}
	defer live.close()
	defer cold.close()
	if cold.present() {
		return nil, retainedStamp{}, ErrQuarantine
	}
	create := flags&unix.O_CREAT != 0
	if create && live.present() || !create && (!live.present() || live.identity.Size != expected) {
		return nil, retainedStamp{}, ErrObjectIdentity
	}
	var prior retainedStamp
	if live.present() {
		prior, err = a.payloadStamp(live.fd)
		if err != nil {
			return nil, retainedStamp{}, err
		}
		if prior.identity != live.identity {
			return nil, retainedStamp{}, ErrObjectIdentity
		}
	}
	if err := a.ctx.Err(); err != nil {
		return nil, retainedStamp{}, err
	}
	file, err := a.openPayload(flags)
	if err != nil {
		return nil, retainedStamp{}, err
	}
	descriptor := int(file.Fd())
	stamp, err := a.boundPayload(descriptor)
	if err != nil || stamp.identity.Size != expected || !create && stamp != prior {
		return nil, retainedStamp{}, errors.Join(ErrObjectIdentity, err, file.Close())
	}
	return file, stamp, nil
}

// whileUnlocked releases only the name-operation flock. The caller still
// owns the durable per-locator application claim. Flock is re-acquired on
// the same independent open description to recheck the names. Errors never
// publish results and need not delay returning to re-acquire the lock.
func (a *anchored) whileUnlocked(work func() error) error {
	if err := a.ctx.Err(); err != nil {
		return err
	}
	if err := unix.Flock(a.ns, unix.LOCK_UN); err != nil {
		return errors.Join(ErrWriterExclusion, err)
	}
	if err := work(); err != nil {
		return err
	}
	if err := flockContext(a.ctx, a.ns); err != nil {
		return err
	}
	return a.verify()
}

// WriteRetainedChunk writes one guarded, exact chunk. The caller must hold
// its live DB writer and path claim for this locator for the whole operation.
// A body read can block; the owning transport must make it context-bound.
// On any error bytes may have landed and the caller must not acknowledge,
// retry in-place, truncate, or clean the object without journal authority.
func (s *StorageRoot) WriteRetainedChunk(ctx context.Context, loc Locator, chunk localio.Chunk, body io.Reader, proof WriterProof) error {
	offset, length, err := chunk.Extent()
	if err != nil {
		return err
	}
	if body == nil {
		return localio.ErrExtent
	}
	return s.use(ctx, loc, proof, func(a *anchored) (err error) {
		flags := uint64(unix.O_WRONLY | unix.O_APPEND)
		if offset == 0 {
			flags = unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL
		}
		file, before, err := a.preparePayload(offset, flags)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, file.Close()) }()
		if err := a.whileUnlocked(func() error {
			if err := streamRetainedChunk(ctx, file, body, length); err != nil {
				return err
			}
			return file.Sync()
		}); err != nil {
			return err
		}
		fd := int(file.Fd())
		after, err := a.boundPayload(fd)
		if err != nil {
			return err
		}
		if after.identity.Device != before.identity.Device || after.identity.Inode != before.identity.Inode ||
			after.uid != before.uid || after.gid != before.gid || after.identity.Size != offset+length {
			return ErrObjectIdentity
		}
		if err := unix.Fsync(a.ns); err != nil {
			return err
		}
		final, err := a.boundPayload(fd)
		if err != nil || final != after {
			return errors.Join(ErrObjectIdentity, err)
		}
		if err := s.visible(a.root, a.ns); err != nil {
			return err
		}
		return ctx.Err()
	})
}

// Use the same capped streaming contract as the non-retained driver. Reject
// too short or too long bodies and readers that never make progress; never
// silently accept the first declared-length bytes of an oversized reader.
func streamRetainedChunk(ctx context.Context, dst io.Writer, src io.Reader, length int64) error {
	buffer := make([]byte, min(length, localio.WriteBufferBytes))
	empty := 0
	for length > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		part := buffer[:min(length, int64(len(buffer)))]
		n, readErr := src.Read(part)
		if n < 0 || n > len(part) {
			return localio.ErrExtent
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if n > 0 {
			written, writeErr := dst.Write(part[:n])
			if writeErr != nil {
				return writeErr
			}
			if written != n {
				return io.ErrShortWrite
			}
			length -= int64(n)
			empty = 0
		} else {
			empty++
		}
		if errors.Is(readErr, io.EOF) {
			if length == 0 {
				return nil
			}
			return io.ErrUnexpectedEOF
		}
		if readErr != nil {
			return readErr
		}
		if empty >= 100 {
			return io.ErrNoProgress
		}
	}
	var extra [1]byte
	for range 100 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := src.Read(extra[:])
		if n != 0 {
			return localio.ErrExcessBody
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return io.ErrNoProgress
}

// Do not expose SectionReader.Outer or the file descriptor to the callback.
type retainedPrefixReader struct {
	ctx     context.Context
	section *io.SectionReader
}

func (r retainedPrefixReader) ReadAt(p []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.section.ReadAt(p, offset)
}

// WithRetainedPrefix passes a bounded read-only checkpoint to the trusted
// callback while the caller owns the durable checking and path claims. A
// digest is returned only while name, inode, mode, and metadata still match.
// The callback must not retain the supplied ReaderAt after it returns.
func (s *StorageRoot) WithRetainedPrefix(ctx context.Context, loc Locator, expectedBytes int64,
	verify func(io.ReaderAt) (string, error), proof WriterProof) (string, error) {
	if expectedBytes <= 0 || expectedBytes > maxObjectSize || verify == nil {
		return "", localio.ErrExtent
	}
	var digest string
	if err := s.use(ctx, loc, proof, func(a *anchored) (err error) {
		file, before, err := a.preparePayload(expectedBytes, unix.O_RDONLY)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, file.Close()) }()
		if err := a.whileUnlocked(func() error {
			reader := retainedPrefixReader{ctx: ctx, section: io.NewSectionReader(file, 0, expectedBytes)}
			var err error
			digest, err = verify(reader)
			return err
		}); err != nil {
			return err
		}
		after, err := a.boundPayload(int(file.Fd()))
		if err != nil || digest == "" || before != after {
			return errors.Join(ErrObjectIdentity, err)
		}
		if err := s.visible(a.root, a.ns); err != nil {
			return err
		}
		return ctx.Err()
	}); err != nil {
		return "", err
	}
	return digest, nil
}
