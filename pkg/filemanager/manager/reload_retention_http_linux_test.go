//go:build linux && go1.24 && ext_upload_reload_lifecycle_sql

package manager

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	ententity "github.com/wzf2000/pagenest-drive/ent/entity"
	entfile "github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/schema"
	entuser "github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/internal/reloadlocalio"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/auth"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver/local"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/dbfs"
	fsmime "github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/mime"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager/entitysource"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/request"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
)

type detachedRetainedHTTPDeps struct{ privateRetainedStartupDeps }

func (*detachedRetainedHTTPDeps) RequestClient(...request.Option) request.Client { return nil }
func (*detachedRetainedHTTPDeps) MimeDetector(context.Context) fsmime.MimeDetector {
	return detachedRetainedHTTPMime{}
}

type detachedRetainedHTTPMime struct{}

func (detachedRetainedHTTPMime) TypeByName(filename string) string {
	return mime.TypeByExtension(filepath.Ext(filename))
}

type detachedRetainedHTTPSettings struct{ setting.Provider }

func (detachedRetainedHTTPSettings) SiteURL(context.Context) *url.URL {
	return &url.URL{Scheme: "https", Host: "retained-http-fixture.invalid"}
}

// This is a detached package HTTP fixture, not the stock router, TLS listener,
// frontend, or startup integration. It uses stock URL signing/verification,
// DBFS resolution, GetEntitySource, and the actual anchored read descriptor.
// The uploaded business rows and committed fence are deliberately seeded by
// the fixture; it does not claim an HTTP upload or background-queue run.
func TestReloadRetentionHTTPGuardedReadFollowsLiveCopy(t *testing.T) {
	const child = "EXT_TEST_DETACHED_RETENTION_HTTP"
	if os.Getenv(child) != "yes" {
		ctx, stop := context.WithTimeout(context.Background(), 18*time.Second)
		defer stop()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReloadRetentionHTTPGuardedReadFollowsLiveCopy$")
		cmd.Env = append(os.Environ(), child+"=yes")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("detached HTTP child: %v\n%s", err, out)
		}
		return
	}
	ctx, stop := context.WithTimeout(context.Background(), 12*time.Second)
	defer stop()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	conn, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "proof.db"))
	must(err)
	conn.SetMaxOpenConns(1)
	db := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, conn)))
	defer db.Close()
	must(db.Schema.Create(ctx))
	must(uploadfence.ProvisionSchema(ctx, db, uploadfence.SchemaSQLite))
	must(reloadretention.ProvisionSchema(ctx, db, reloadretention.SQLite))
	must(reloadretention.ProvisionOutboxSchema(ctx, db, reloadretention.SQLite))
	must(reloadretention.ProvisionCommittedOrphanSchema(ctx, db, reloadretention.SQLite))
	must(inventory.ProvisionReloadRetentionReferenceIndexes(ctx, db, reloadretention.SQLite))
	root := t.TempDir()
	must(os.Chmod(root, 0700))
	storage, err := reloadobject.ProvisionStorageRoot(root)
	must(err)
	defer storage.Close()
	ordinary, err := reloadobject.OpenOrdinaryGate(storage, root)
	must(err)
	defer ordinary.Close()
	must(local.InstallReloadLocalIsolation(ordinary))
	encoder, err := hashid.New("detached-retention-http-fixture")
	must(err)
	files := inventory.NewFileClient(db, conf.SQLiteDB, encoder)
	dep := &detachedRetainedHTTPDeps{privateRetainedStartupDeps{db: db, files: files}}
	runtime, err := OpenRetainedReloadRuntime(ctx, dep, root, storage.Identity())
	must(err)
	defer runtime.Close()

	const payload = "detached-payload"
	const baseChunk int64 = 5
	policy := db.StoragePolicy.Create().SetName("http-private-local").SetType(types.PolicyTypeLocal).
		SetSettings(&types.PolicySetting{ChunkSize: baseChunk}).SaveX(ctx)
	group := db.Group.Create().SetName("http-private-members").SetPermissions(&boolset.BooleanSet{0}).
		SetStoragePolicyID(policy.ID).SaveX(ctx)
	user := func(name string) *ent.User {
		return db.User.Create().SetEmail(name + "@example.test").SetNick(name).SetStatus(entuser.StatusActive).SetGroup(group).SaveX(ctx)
	}
	owner, recipient := user("original"), user("recipient")
	folder := func(u *ent.User) *ent.File {
		return db.File.Create().SetName(inventory.RootFolderName).SetOwner(u).SetType(int(types.FileTypeFolder)).SaveX(ctx)
	}
	sourceFolder, copyFolder := folder(owner), folder(recipient)
	raw, err := uploadfence.NewSessionID()
	must(err)
	loc, err := reloadobject.ForSession(raw)
	must(err)
	absolute := filepath.Join(root, filepath.FromSlash(loc.RelativeKey))
	obj := db.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource(absolute).SetSize(int64(len(payload))).
		SetUser(owner).SetStoragePolicy(policy).SaveX(ctx)
	original := db.File.Create().SetName("original.txt").SetOwner(owner).SetParent(sourceFolder).SetType(int(types.FileTypeFile)).
		SetPrimaryEntity(obj.ID).SetSize(obj.Size).SetStoragePolicyFiles(policy.ID).AddEntities(obj).SaveX(ctx)
	// Produce actual anchored bytes over the private writer domain, not via an
	// ordinary local driver or pathname accepted by the HTTP handler.
	must(runtime.retained.leases.with(ctx, loc, func(held context.Context, prove reloadobject.WriterProof) error {
		for offset, index := int64(0), int64(0); offset < int64(len(payload)); offset, index = offset+baseChunk, index+1 {
			part := payload[offset:min(offset+baseChunk, int64(len(payload)))]
			chunk := localio.Chunk{Index: index, ChunkBytes: baseChunk, TotalBytes: int64(len(payload)), ContentLength: int64(len(part))}
			if err := runtime.retained.storage.WriteRetainedChunk(held, loc, chunk, strings.NewReader(part), prove); err != nil {
				return err
			}
		}
		return nil
	}))
	reg := reloadretention.Registration{SessionKey: loc.SessionKey, LocatorKey: loc.KeySHA256, BindingKey: strings.Repeat("b", 64),
		OwnerID: int64(owner.ID), FileID: int64(original.ID), EntityID: int64(obj.ID), PolicyID: int64(policy.ID),
		ExpiresUnix: time.Now().Add(time.Hour).Unix(), TotalBytes: obj.Size, ChunkBytes: baseChunk}
	_, seed, seeded, err := inventory.WithTx(ctx, files)
	must(err)
	defer inventory.Rollback(seed)
	sqlTx, err := seed.UploadFenceExecutor()
	must(err)
	must(reloadretention.InsertRegistrationOn(seeded, sqlTx, reg))
	_, err = sqlTx.ExecContext(seeded, `INSERT INTO upload_reload_fence_v1
		(session_key,binding_key,epoch_key,operation_key,fence_state,next_index) VALUES (?,?,?,?,?,?)`,
		reg.SessionKey, reg.BindingKey, strings.Repeat("c", 64), "", "committed", 1+(reg.TotalBytes-1)/reg.ChunkBytes)
	must(err)
	must(inventory.Commit(seed))

	logger := logging.NewConsoleLogger(logging.LevelError)
	signer := auth.HMACAuth{SecretKey: []byte("detached-local-only-retention-http-fixture")}
	settings := detachedRetainedHTTPSettings{}
	pickManager := func(u *ent.User) *manager {
		filesystem := dbfs.NewDatabaseFS(u, files, nil, logger, nil, settings, nil, encoder, nil, nil, nil, nil)
		return &manager{dep: dep, fs: filesystem, hasher: encoder, auth: signer, settings: settings, l: logger, config: dep.ConfigProvider()}
	}
	issue := func(u *ent.User, id int) (*entitysource.EntityUrl, error) {
		attached, err := db.File.Query().Where(entfile.IDEQ(id), entfile.OwnerIDEQ(u.ID), entfile.DeletedAtIsNil(),
			entfile.PrimaryEntityEQ(obj.ID), entfile.HasEntitiesWith(ententity.IDEQ(obj.ID), ententity.DeletedAtIsNil())).Only(ctx)
		if err != nil {
			return nil, err
		}
		selected, err := pickManager(u).GetEntitySource(ctx, attached.PrimaryEntity, fs.WithPolicy(policy))
		if err != nil {
			return nil, err
		}
		defer selected.Close()
		expires := time.Now().Add(time.Minute)
		return selected.Url(ctx, entitysource.WithDownload(true), entitysource.WithExpire(&expires), entitysource.WithDisplayName(attached.Name))
	}
	if u, e := issue(recipient, original.ID); u != nil || !ent.IsNotFound(e) {
		t.Fatal("fixture authorized a different owner to mint a download")
	}
	// The actual stock router checks this same signature and typed hash ID
	// before asking DBFS for the entity. Local error statuses here describe
	// this detached handler, not the full application's API envelopes.
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/file/content/{id}/{speed}/{name}", func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err := auth.CheckURI(req.Context(), signer, req.URL); err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		id, err := encoder.Decode(req.PathValue("id"), hashid.EntityID)
		if err != nil || id <= 0 || req.PathValue("speed") != "0" {
			http.NotFound(w, req)
			return
		}
		actual, err := pickManager(recipient).GetEntitySource(req.Context(), id, fs.WithPolicy(policy))
		if err != nil {
			http.NotFound(w, req)
			return
		}
		defer actual.Close()
		if actual.LocalPath(req.Context()) != "" {
			t.Fatal("guarded read exposed a raw source path")
		}
		actual.Serve(w, req, entitysource.WithDownload(req.URL.Query().Get("download") != ""),
			entitysource.WithDisplayName(req.PathValue("name")), entitysource.WithContext(req.Context()))
	})
	probe := func(method, target, byteRange string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, nil).WithContext(ctx)
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		return out
	}
	assertResponse := func(out *httptest.ResponseRecorder, status int, body, length, contentRange, filename string) {
		t.Helper()
		mimeType, fields, err := mime.ParseMediaType(out.Header().Get("Content-Disposition"))
		if out.Code != status || out.Body.String() != body || out.Header().Get("Content-Length") != length ||
			out.Header().Get("Content-Range") != contentRange || out.Header().Get("Accept-Ranges") != "bytes" ||
			err != nil || mimeType != "attachment" || fields["filename"] != filename ||
			strings.Contains(out.Header().Get("Content-Disposition"), reloadobject.Namespace) {
			t.Fatalf("stock descriptor HTTP result mismatch: status=%d body-bytes=%d headers=%v", out.Code, out.Body.Len(), out.Header())
		}
	}
	firstURL, err := issue(owner, original.ID)
	must(err)
	fullLength := strconv.Itoa(len(payload))
	assertResponse(probe(http.MethodGet, firstURL.Url, ""), http.StatusOK, payload, fullLength, "", original.Name)

	current := func(id int) *ent.File {
		return db.File.Query().Where(entfile.IDEQ(id)).WithEntities().WithMetadata().OnlyX(ctx)
	}
	copies, _, err := files.Copy(ctx, []*ent.File{current(original.ID)}, map[int][]*ent.File{sourceFolder.ID: {copyFolder}})
	must(err)
	copy := copies[original.ID][0]
	const copyName = "副本.txt"
	db.File.UpdateOneID(copy.ID).SetName(copyName).ExecX(ctx)
	detach := func(id int, u *ent.User, last bool) {
		t.Helper()
		selected := current(id)
		fc, tx, held, err := inventory.WithTx(ctx, files)
		must(err)
		defer inventory.Rollback(tx)
		must(inventory.LockStorageUsers(held, tx, u.ID))
		stale, diff, err := fc.Delete(held, []*ent.File{selected}, nil)
		must(err)
		if (last && (len(stale) != 1 || stale[0].ID != obj.ID)) || (!last && len(stale) != 0) || diff[u.ID] != -obj.Size {
			t.Fatal("stock detach chose the wrong retained reference")
		}
		// Logical detachment only. No HTTP quota assertion or background
		// retirement is inferred from this detached fixture.
		must(inventory.Commit(tx))
	}
	detach(original.ID, owner, false)
	if _, err := db.File.Get(schema.SkipSoftDelete(ctx), original.ID); !ent.IsNotFound(err) {
		t.Fatalf("original survived logical deletion: %v", err)
	}
	if forged, err := issue(owner, copy.ID); forged != nil || !ent.IsNotFound(err) {
		t.Fatal("the original owner could mint a URL for the recipient's copy")
	}
	copyURL, err := issue(recipient, copy.ID)
	must(err)
	unsigned, err := url.Parse(copyURL.Url)
	must(err)
	unsigned.RawQuery = ""
	if out := probe(http.MethodGet, unsigned.String(), ""); out.Code != http.StatusForbidden || out.Body.Len() != 0 {
		t.Fatal("unsigned HTTP request reached the guarded reader")
	}
	assertResponse(probe(http.MethodGet, copyURL.Url, ""), http.StatusOK, payload, fullLength, "", copyName)
	assertResponse(probe(http.MethodHead, copyURL.Url, ""), http.StatusOK, "", fullLength, "", copyName)
	assertResponse(probe(http.MethodGet, copyURL.Url, "bytes=2-6"), http.StatusPartialContent, payload[2:7], "5",
		fmt.Sprintf("bytes 2-6/%d", len(payload)), copyName)
	detach(copy.ID, recipient, true)
	if out := probe(http.MethodGet, copyURL.Url, ""); out.Code != http.StatusNotFound || strings.Contains(out.Body.String(), payload) {
		t.Fatal("last-reference deletion left signed access to retained bytes")
	}
	if bytes, err := os.ReadFile(absolute); err != nil || string(bytes) != payload {
		t.Fatal("the detached HTTP fixture performed physical retirement")
	}
	if fd, err := ordinary.OpenRead(ctx, absolute); fd != nil || !errors.Is(err, reloadobject.ErrReservedPath) {
		if fd != nil {
			_ = fd.Close()
		}
		t.Fatalf("ordinary descriptor unexpectedly admitted the reserved source: %v", err)
	}
}
