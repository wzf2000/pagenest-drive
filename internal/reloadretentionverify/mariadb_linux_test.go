//go:build linux && ext_upload_reload_lifecycle_sql

package reloadretentionverify

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/go-sql-driver/mysql"
)

var mariaFixture = regexp.MustCompile(`^/tmp/ext-upload-lifecycle-maria-([0-9a-f]{12})$`)
var mariaSecret = regexp.MustCompile(`^[0-9a-f]{64}\n$`)

func fixtureMetadata(t *testing.T, path string, want os.FileMode) os.FileInfo {
	t.Helper()
	actual, err := filepath.EvalSymlinks(path)
	if err != nil || actual != path {
		t.Fatal("MariaDB fixture path must be canonical")
	}
	st, err := os.Lstat(path)
	if err != nil || st.Mode() != want || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		t.Fatal("wrong owner, type, or permission on private MariaDB fixture path")
	}
	return st
}

// The daemon is managed by the coordinating operator. Only a caller-owned
// Unix-only, freshly initialized instance is admissible; no DSN or TCP input.
func TestUploadReloadLifecycleMariaDB(t *testing.T) {
	ctx, writer, peer := openPrivateMariaLifecycleFixture(t)
	verifySQLLifecycle(t, ctx, writer, peer, uploadfence.SchemaMariaDB, reloadretention.MariaDB)
}

// All MariaDB lanes use the same exclusive claim. Neither lane may adopt an
// already claimed or nonempty fixture, even if the other did not finish.
func openPrivateMariaLifecycleFixture(t *testing.T) (context.Context, *sql.DB, *sql.DB) {
	t.Helper()
	stage, configured := os.LookupEnv("EXT_UPLOAD_LIFECYCLE_MARIA_LOCAL_DIR")
	if !configured {
		t.Skip("no separate private MariaDB socket fixture configured")
	}
	match := mariaFixture.FindStringSubmatch(stage)
	if len(match) != 2 {
		t.Fatal("not a supported private MariaDB fixture directory")
	}
	fixtureMetadata(t, stage, os.ModeDir|0o700)
	path := filepath.Join(stage, "fixture.sock")
	sock := fixtureMetadata(t, path, os.ModeSocket|0o770)
	key := filepath.Join(stage, "password")
	st := fixtureMetadata(t, key, 0o600)
	if st.Size() != 65 || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		t.Fatal("invalid private MariaDB credential inode")
	}
	file, err := os.OpenFile(key, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal("could not open private MariaDB credential")
	}
	wire, readErr := io.ReadAll(io.LimitReader(file, 66))
	seen, statErr := file.Stat()
	closeErr := file.Close()
	if readErr != nil || statErr != nil || closeErr != nil || !os.SameFile(st, seen) || !mariaSecret.Match(wire) {
		t.Fatal("invalid private MariaDB credential bytes")
	}
	claim, err := os.OpenFile(filepath.Join(stage, "sql-lifecycle.claim"), os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		t.Fatal("private MariaDB fixture already claimed or unavailable")
	}
	_ = claim.Close() // One-shot marker remains alongside the operator's fixture evidence.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	t.Cleanup(cancel)
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd = "ext_lfc_"+match[1], string(wire[:64])
	cfg.Net, cfg.Addr, cfg.DBName = "unix", path, "ext_reload_lifecycle_"+match[1]
	cfg.Timeout, cfg.ReadTimeout, cfg.WriteTimeout = 5*time.Second, 6*time.Second, 6*time.Second
	writer := sqlPool(t, ctx, "mysql", cfg.FormatDSN())
	peer := sqlPool(t, ctx, "mysql", cfg.FormatDSN())
	for _, db := range []*sql.DB{writer, peer} {
		var database, user, socket, version string
		var skipNetworking, flushMode int
		if e := db.QueryRowContext(ctx, "SELECT DATABASE(),CURRENT_USER(),@@socket,VERSION(),@@skip_networking,@@innodb_flush_log_at_trx_commit").
			Scan(&database, &user, &socket, &version, &skipNetworking, &flushMode); e != nil || database != cfg.DBName || user != cfg.User+"@localhost" ||
			socket != path || !strings.Contains(strings.ToLower(version), "mariadb") || skipNetworking != 1 || flushMode != 1 ||
			!os.SameFile(sock, fixtureMetadata(t, path, os.ModeSocket|0o770)) {
			t.Fatal("admitted MariaDB fixture must remain the exact socket-only, durable, synthetic account/database")
		}
		var tables, routines, widePrivileges int
		if e := db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE()),"+
			"(SELECT COUNT(*) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA=DATABASE()),"+
			"(SELECT COUNT(*) FROM information_schema.USER_PRIVILEGES WHERE GRANTEE=? AND PRIVILEGE_TYPE<>'USAGE')", "'"+cfg.User+"'@'localhost'").
			Scan(&tables, &routines, &widePrivileges); e != nil || tables != 0 || routines != 0 || widePrivileges != 0 {
			t.Fatal("private MariaDB fixture must have no existing business objects or server-wide privileges")
		}
	}
	return ctx, writer, peer
}
