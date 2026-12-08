package dbfs

import (
	"context"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
)

func TestEXTSharedFileRecycleDropsDerivedInfoAndCapability(t *testing.T) {
	f := newFile(nil, &ent.File{Name: "synthetic"})
	f.CapabilitiesBs = &boolset.BooleanSet{0xff}
	f.FileExtendedInfo = &fs.FileExtendedInfo{}
	f.FileFolderSummary = &fs.FolderSummary{}
	f.disableView = true
	f.Recycle()
	if f.CapabilitiesBs != nil || f.FileExtendedInfo != nil || f.FileFolderSummary != nil || f.disableView {
		t.Fatal("a pooled file retained another operation's derived permissions or information")
	}
}

func TestEXTShareShortcutRoutingProtectionReadsAfterApplicationLock(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	entry, err := f.client.File.Create().SetOwner(f.user).SetParent(f.root).SetName("legacy-link").
		SetType(int(types.FileTypeFolder)).SetIsSymbolic(true).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const oldTarget = "cloudreve://oldShare@share"
	if _, err := f.client.Metadata.Create().SetFile(entry).SetName(MetadataSharedRedirect).SetValue(oldTarget).SetIsPublic(true).Save(ctx); err != nil {
		t.Fatal(err)
	}
	db := f.databaseFS()
	defer db.Recycle()
	marked := false
	db.fileClient = &davBeforeLockFileClient{FileClient: db.fileClient, before: func() {
		if _, err := f.client.Metadata.Create().SetFile(entry).SetName(MetadataEXTShareShortcut).SetValue("1").SetIsPublic(true).Save(ctx); err != nil {
			t.Fatal(err)
		}
		marked = true
	}}
	uri, _ := fs.NewUriFromString("cloudreve://my/legacy-link")
	if err := db.PatchMetadata(ctx, []*fs.URI{uri}, fs.MetadataPatch{Key: MetadataSharedRedirect, Value: "cloudreve://newShare@share"}); err == nil {
		t.Fatal("routing metadata changed after bookmark became protected")
	}
	if !marked {
		t.Fatal("application-lock hook was not exercised")
	}
	if err := db.fileClient.QueryMetadata(ctx, entry); err != nil {
		t.Fatal(err)
	}
	for _, meta := range entry.Edges.Metadata {
		if meta.Name == MetadataSharedRedirect && meta.Value != oldTarget {
			t.Fatal("routing changed despite locked current-state guard")
		}
	}
}
