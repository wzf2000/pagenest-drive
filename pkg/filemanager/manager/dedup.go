package manager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"

	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

func (m *manager) ListDuplicateFiles(ctx context.Context, args *inventory.ListDuplicateFilesParameters) (*inventory.ListDuplicateFilesResult, error) {
	if m.user == nil || inventory.IsAnonymousUser(m.user) {
		return nil, serializer.NewError(serializer.CodeCheckLogin, "Login required", nil)
	}
	return m.dep.FileClient().ListDuplicateFiles(ctx, m.user.ID, args)
}

func (m *manager) ensureVerifiedSessionSHA256(ctx context.Context, session *fs.UploadSession, d driver.Handler) {
	if session == nil || session.Props == nil || session.VerifiedContentSHA256 != "" {
		return
	}
	if session.Props.EntityType != nil && *session.Props.EntityType != types.EntityTypeVersion {
		return
	}
	if sha, ok := computeVerifiedDriverSHA256(ctx, d, session.Props.SavePath, session.Props.Size); ok {
		session.VerifiedContentSHA256 = sha
	}
}

func computeVerifiedDriverSHA256(ctx context.Context, d driver.Handler, savePath string, expectedSize int64) (string, bool) {
	if d == nil || savePath == "" || expectedSize < 0 {
		return "", false
	}
	if !d.Capabilities().StaticFeatures.Enabled(int(driver.HandlerCapabilityInboundGet)) {
		return "", false
	}
	f, err := d.Open(ctx, savePath)
	if err != nil {
		return "", false
	}
	defer f.Close()

	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil || n != expectedSize {
		return "", false
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

type streamSHA256Counter struct {
	rc    io.ReadCloser
	hash  hash.Hash
	count int64
}

func newStreamSHA256Counter(rc io.ReadCloser) *streamSHA256Counter {
	return &streamSHA256Counter{
		rc:   rc,
		hash: sha256.New(),
	}
}

func (s *streamSHA256Counter) Read(p []byte) (int, error) {
	n, err := s.rc.Read(p)
	if n > 0 {
		_, _ = s.hash.Write(p[:n])
		s.count += int64(n)
	}
	return n, err
}

func (s *streamSHA256Counter) Close() error {
	return s.rc.Close()
}

func (s *streamSHA256Counter) VerifiedHex(expectedSize int64) (string, bool) {
	if expectedSize < 0 || s.count != expectedSize {
		return "", false
	}
	return hex.EncodeToString(s.hash.Sum(nil)), true
}
