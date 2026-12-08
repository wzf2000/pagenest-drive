package manager

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/gofrs/uuid"
)

type importedFileFixture struct {
	fs.File
	object   fs.Entity
	symbolic bool
}

func (f importedFileFixture) Type() types.FileType     { return types.FileTypeFile }
func (f importedFileFixture) IsSymbolic() bool         { return f.symbolic }
func (f importedFileFixture) PrimaryEntity() fs.Entity { return f.object }
func (f importedFileFixture) Entities() []fs.Entity    { return []fs.Entity{f.object} }

func TestEXTImportScopedSourceBoundaries(t *testing.T) {
	base := t.TempDir()
	source := filepath.Join(base, "imported")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{base, filepath.Join(base, "{uid}", "{datetime}"), filepath.Join(base, "user-{uid}")} {
		if err := validateScopedLocalImport(rule, source); err != nil {
			t.Fatalf("valid root %s: %v", rule, err)
		}
	}
	for _, rule := range []string{"", ".", "/", "{uid}/uploads", filepath.Join(base, "elsewhere")} {
		if err := validateScopedLocalImport(rule, source); err == nil {
			t.Fatalf("ambiguous/outside root accepted: %q", rule)
		}
	}
	if err := validateScopedLocalImport(base, base+"-other"); err == nil {
		t.Fatal("string-prefix sibling accepted")
	}
	if err := validateScopedLocalImport(base, filepath.Join(source, "x")+"/../"); err == nil {
		t.Fatal("parent traversal accepted")
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	if err := validateScopedLocalImport(base, link); err == nil {
		t.Fatal("scoped symlink accepted")
	}
}

func TestEXTImportIdempotenceAndPreservedVersionCollision(t *testing.T) {
	modified := time.Unix(12345, 123000000)
	object := fs.NewEntity(&ent.Entity{ID: 1, Source: "/private/original.txt", Size: 8, UpdatedAt: modified, StoragePolicyEntities: 5, RecycleOptions: &types.EntityRecycleOption{UnlinkOnly: true}})
	file := importedFileFixture{object: object}
	source := fs.PhysicalObject{Source: "/private/original.txt", Size: 8, LastModify: modified}
	if !sameImportedObject(file, 5, source) {
		t.Fatal("matching import not idempotent")
	}
	if !sameImportedObject(file, 5, source, true) {
		t.Fatal("preserved import should remain idempotent")
	}
	oldPredicate := source
	oldPredicate.LastModify = modified.Add(time.Nanosecond)
	if !sameImportedObject(file, 5, oldPredicate, true) {
		t.Fatal("unstamped protected rows must retain the legacy millisecond predicate")
	}
	oldPredicate.LastModify = time.Time{}
	if !sameImportedObject(file, 5, oldPredicate, true) {
		t.Fatal("unstamped path lost its original missing-mtime semantics")
	}
	coarse := *object.Model()
	coarse.UpdatedAt = modified.Truncate(time.Second)
	if sameImportedObject(importedFileFixture{object: fs.NewEntity(&coarse)}, 5, source, true) {
		t.Fatal("lost fractions in an old MariaDB row must not be guessed")
	}
	legacyObject := *object.Model()
	legacyObject.RecycleOptions = nil
	legacyFile := importedFileFixture{object: fs.NewEntity(&legacyObject)}
	if sameImportedObject(legacyFile, 5, source, true) {
		t.Fatal("legacy destination silently claimed preserved source")
	}
	if !sameImportedObject(legacyFile, 5, source, false) {
		t.Fatal("legacy idempotence unexpectedly changed")
	}
	for _, mutate := range []func(*fs.PhysicalObject){func(s *fs.PhysicalObject) { s.Size++ }, func(s *fs.PhysicalObject) { s.Source += "-other" }, func(s *fs.PhysicalObject) { s.LastModify = s.LastModify.Add(time.Second) }} {
		s := source
		mutate(&s)
		if sameImportedObject(file, 5, s) {
			t.Fatal("mismatching destination treated as already imported")
		}
	}
	if sameImportedObject(file, 6, source) {
		t.Fatal("different policy treated as same source")
	}
	if err := fs.RejectPreservedImportOverwrite(file, 5, source.Source); err == nil {
		t.Fatal("{filename}-style same source overwrite accepted")
	}
	if err := fs.RejectPreservedImportOverwrite(file, 5, source.Source+"-new-version"); err != nil {
		t.Fatalf("new physical version path rejected: %v", err)
	}
	if err := fs.RejectPreservedImportOverwrite(file, 6, source.Source, true); err == nil {
		t.Fatal("different local policy alias bypassed preserved source")
	}
	if err := fs.RejectPreservedImportOverwrite(file, 6, "/private/unused/../original.txt", true); err == nil {
		t.Fatal("canonical local path alias bypassed preserved source")
	}
	if err := fs.RejectPreservedImportOverwrite(file, 6, source.Source, false); err != nil {
		t.Fatal("different cloud namespace was conflated with local source")
	}
}

func TestEXTStampedImportUsesExactSourceMtimeRegardlessOfRepeatIntent(t *testing.T) {
	mtime := time.Unix(12345, 123456789).UTC()
	for _, mode := range []struct {
		name    string
		request []bool
	}{
		{name: "legacy-default"},
		{name: "legacy-explicit", request: []bool{false}},
		{name: "preserved", request: []bool{true}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			for _, tc := range []struct {
				name   string
				mutate func(*ent.Entity, *fs.PhysicalObject)
				want   bool
			}{
				{name: "precise-with-coarse-sql-updated-at", want: true},
				{name: "entity-updated-at-changed", want: true, mutate: func(e *ent.Entity, _ *fs.PhysicalObject) {
					e.UpdatedAt = mtime.Add(time.Hour)
				}},
				{name: "equivalent-instant-from-another-zone", want: true, mutate: func(_ *ent.Entity, s *fs.PhysicalObject) {
					s.LastModify = mtime.In(time.FixedZone("source-offset", 9*3600))
				}},
				{name: "different-nanosecond-in-same-millisecond-despite-fallback-rival", mutate: func(e *ent.Entity, s *fs.PhysicalObject) {
					s.LastModify = mtime.Add(time.Nanosecond)
					e.UpdatedAt = s.LastModify
				}},
				{name: "missing-source-mtime", mutate: func(_ *ent.Entity, s *fs.PhysicalObject) { s.LastModify = time.Time{} }},
				{name: "invalid-zero-stamp-despite-fallback-match", mutate: func(e *ent.Entity, _ *fs.PhysicalObject) {
					e.RecycleOptions.EXTImportSourceMtime = &time.Time{}
					e.UpdatedAt = mtime
				}},
				{name: "stamp-without-unlink-protection", mutate: func(e *ent.Entity, _ *fs.PhysicalObject) { e.RecycleOptions.UnlinkOnly = false }},
				{name: "different-policy", mutate: func(e *ent.Entity, _ *fs.PhysicalObject) { e.StoragePolicyEntities++ }},
				{name: "alternate-physical-source", mutate: func(_ *ent.Entity, s *fs.PhysicalObject) { s.Source += ".other" }},
				{name: "different-size", mutate: func(_ *ent.Entity, s *fs.PhysicalObject) { s.Size++ }},
				{name: "unfinished-upload", mutate: func(e *ent.Entity, _ *fs.PhysicalObject) {
					session := uuid.Must(uuid.NewV4())
					e.UploadSessionID = &session
				}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					model := &ent.Entity{ID: 1, Source: "/private/original.txt", Size: 8, UpdatedAt: mtime.Truncate(time.Second),
						StoragePolicyEntities: 5, RecycleOptions: &types.EntityRecycleOption{UnlinkOnly: true, EXTImportSourceMtime: &mtime}}
					source := fs.PhysicalObject{Source: model.Source, Size: model.Size, LastModify: mtime}
					if tc.mutate != nil {
						tc.mutate(model, &source)
					}
					file := importedFileFixture{object: fs.NewEntity(model)}
					if got := sameImportedObject(file, 5, source, mode.request...); got != tc.want {
						t.Fatalf("sameImportedObject=%t, want %t", got, tc.want)
					}
				})
			}
		})
	}
}
