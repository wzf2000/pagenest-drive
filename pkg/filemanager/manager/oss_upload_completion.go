package manager

import (
	"context"
	"fmt"
	"strings"

	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
)

// Bind the proof to the exact reservation and the account that created it.
// It can be checked after the completed upload session is evicted from Redis.
func ossUploadCompletionClaims(owner int, sessionID, fileID, entityID string) string {
	return fmt.Sprintf("ext-oss-upload-completion-v1:%d:%s:%s:%s", owner, sessionID, fileID, entityID)
}

func (m *manager) ossUploadCompletionToken(session *fs.UploadSession) string {
	fileID := hashid.EncodeFileID(m.hasher, session.FileID)
	entityID := hashid.EncodeEntityID(m.hasher, session.EntityID)
	claims := ossUploadCompletionClaims(session.UID, session.Props.UploadSessionID, fileID, entityID)
	return fileID + "." + entityID + "." + m.auth.Sign(claims, session.Props.ExpireAt.Unix())
}

func (m *manager) OSSUploadCompleted(ctx context.Context, sessionID, token string) (bool, error) {
	fields := strings.SplitN(token, ".", 3)
	if m.stateless || m.user == nil || m.user.ID <= 0 || len(fields) != 3 {
		return false, nil
	}

	claims := ossUploadCompletionClaims(m.user.ID, sessionID, fields[0], fields[1])
	if m.auth.Check(claims, fields[2]) != nil {
		return false, nil
	}
	fileID, err := m.hasher.Decode(fields[0], hashid.FileID)
	if err != nil {
		return false, nil
	}
	entityID, err := m.hasher.Decode(fields[1], hashid.EntityID)
	if err != nil {
		return false, nil
	}

	return m.dep.FileClient().HasPublishedUploadEntity(ctx, m.user.ID, fileID, entityID)
}
