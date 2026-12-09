package manager

import (
	"context"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/pkg/auth"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
)

func TestOSSUploadCompletionRejectsExpiredToken(t *testing.T) {
	const sessionID = "cbb14ceb-752a-41e8-a3f8-709ff0ae29ab"
	encoder, err := hashid.New("test-hashid")
	if err != nil {
		t.Fatal(err)
	}
	m := &manager{
		user:   &ent.User{ID: 17},
		hasher: encoder,
		auth:   auth.HMACAuth{SecretKey: []byte("test-oss-completion")},
	}
	expired := &fs.UploadSession{
		UID: 17, FileID: 2, EntityID: 3,
		Props: &fs.UploadProps{UploadSessionID: sessionID, ExpireAt: time.Now().Add(-time.Minute)},
	}
	// An expired proof must fail before accessing the database.
	confirmed, err := m.OSSUploadCompleted(context.Background(), sessionID, m.ossUploadCompletionToken(expired))
	if confirmed || err != nil {
		t.Fatalf("expired proof returned %t, %v", confirmed, err)
	}
}
