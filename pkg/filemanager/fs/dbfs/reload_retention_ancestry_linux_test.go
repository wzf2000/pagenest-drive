//go:build linux && go1.24 && ext_upload_fence_sqlite

package dbfs

import (
	"errors"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"golang.org/x/tools/container/intsets"
)

func TestReloadRetentionAncestryDBFSRouteAdmission(t *testing.T) {
	f := newReloadLifecycle(t)
	for _, provision := range []func() error{
		func() error { return reloadretention.ProvisionSchema(f.ctx, f.fixture.client, reloadretention.SQLite) },
		func() error {
			return reloadretention.ProvisionOutboxSchema(f.ctx, f.fixture.client, reloadretention.SQLite)
		},
	} {
		if err := provision(); err != nil {
			t.Fatal(err)
		}
	}
	storage, err := reloadobject.ProvisionStorageRoot(f.directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storage.Close() })
	root := f.fixture.root
	parent := f.fixture.folder(root, "pending-parent")
	_ = f.fixture.folder(parent, "nested")
	target := f.fixture.folder(root, "ordinary")
	_ = f.fixture.folder(root, "dav-source")
	active, err := seedRetainedApp(t, f, "pending-parent/nested/child.bin", time.Now().Add(time.Minute), f.directory)
	if err != nil {
		t.Fatal(err)
	}
	// Pure in-memory lock loss represents an application restart. The
	// transaction guard, not the old process token, must now refuse changes.
	if err := f.fs.ls.Unlock(time.Now(), active.session.LockToken); err != nil {
		t.Fatal(err)
	}
	from, dest, home := davURI(t, "/pending-parent"), davURI(t, "/ordinary"), davURI(t, "/")
	checks := []struct {
		name string
		run  func() error
	}{
		{"rename", func() error { _, err := f.fs.Rename(f.ctx, from, "renamed"); return err }},
		{"trash", func() error { return f.fs.SoftDelete(f.ctx, from) }},
		{"move", func() error { return f.fs.MoveOrCopy(f.ctx, []*fs.URI{from}, dest, false) }},
		{"copy", func() error { return f.fs.MoveOrCopy(f.ctx, []*fs.URI{from}, dest, true) }},
		{"DAV infinite copy", func() error {
			opts := &DAVCopyMoveOptions{DestinationName: "recursive-copy", Depth: intsets.MaxInt}
			return f.fs.MoveOrCopy(WithDAVCopyMove(f.ctx, opts), []*fs.URI{from}, dest, true)
		}},
		{"DAV move", func() error {
			opts := &DAVCopyMoveOptions{DestinationName: "dav-move", Depth: intsets.MaxInt}
			return f.fs.MoveOrCopy(WithDAVCopyMove(f.ctx, opts), []*fs.URI{from}, dest, false)
		}},
		{"DAV replace a tree with pending child", func() error {
			opts := &DAVCopyMoveOptions{DestinationName: "pending-parent", Depth: intsets.MaxInt, Overwrite: true}
			return f.fs.MoveOrCopy(WithDAVCopyMove(f.ctx, opts), []*fs.URI{davURI(t, "/dav-source")}, home, true)
		}},
	}
	for _, each := range checks {
		if err := each.run(); !errors.Is(err, inventory.ErrReloadRetainedEntity) {
			t.Fatalf("%s did not refuse current nested reservation: %v", each.name, err)
		}
	}
	opts := &DAVCopyMoveOptions{DestinationName: "shallow-copy", Depth: 0}
	if err := f.fs.MoveOrCopy(WithDAVCopyMove(f.ctx, opts), []*fs.URI{from}, dest, true); err != nil {
		t.Fatalf("ordinary Depth:0 copy was incorrectly blocked: %v", err)
	}
	copy, err := f.fixture.client.File.Query().Where(file.FileChildren(target.ID), file.Name("shallow-copy")).Only(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := f.fixture.client.File.Query().Where(file.FileChildren(copy.ID)).Count(f.ctx); err != nil || n != 0 {
		t.Fatalf("Depth:0 operation copied a retained descendant: count=%d err=%v", n, err)
	}
	if after, err := f.fixture.client.File.Get(f.ctx, parent.ID); err != nil || after.Name != "pending-parent" || after.FileChildren != root.ID {
		t.Fatalf("rejected operations edited the original ancestor: %+v %v", after, err)
	}
}
