package inventory

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	sqlite "github.com/cloudreve/Cloudreve/v4/internal/sqlitecompat"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
)

type extSQLiteConfig struct {
	conf.ConfigProvider
	database conf.Database
}

func (c extSQLiteConfig) Database() *conf.Database { return &c.database }
func (c extSQLiteConfig) System() *conf.System     { return &conf.System{} }

func TestEXTSQLiteFileAndURLConfigurationsUseForkAndForeignKeys(t *testing.T) {
	for _, dbType := range []conf.DBType{conf.SQLiteDB, conf.SQLite3DB, ""} {
		for _, asURL := range []bool{false, true} {
			t.Run(string(dbType)+map[bool]string{false: "/file", true: "/url"}[asURL], func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "configured.db")
				cfg := extSQLiteConfig{database: conf.Database{Type: dbType, DBFile: path}}
				if asURL {
					cfg.database.DatabaseURL = "file:" + path + "?_pragma=busy_timeout(0)"
				}
				client, err := NewRawEntClient(logging.NewConsoleLogger(logging.LevelError), cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
				ctx := context.Background()
				if _, err := client.ExecContext(ctx, "CREATE TABLE parent(id INTEGER PRIMARY KEY); CREATE TABLE child(id INTEGER PRIMARY KEY,parent_id INTEGER REFERENCES parent(id))"); err != nil {
					t.Fatal(err)
				}
				_, err = client.ExecContext(ctx, "INSERT INTO child VALUES(1,999)")
				var forkError *sqlite.Error
				if !errors.As(err, &forkError) || forkError.Code()&255 != 19 {
					t.Fatalf("configuration bypassed fork or FK hook: %T / %v", err, err)
				}
			})
		}
	}
}
