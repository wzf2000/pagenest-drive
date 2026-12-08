package inventory

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
)

const (
	adoptionDatabaseVersion = "4.3.0"
	adoptionMarker          = DBVersionPrefix + adoptionDatabaseVersion
	adoptionHashSalt        = "synthetic-adoption-hash-salt"
	adoptionSigningKey      = "synthetic-adoption-signing-key"
	adoptionSiteID          = "e98c84b9-96d2-4530-bca1-b1a0d809f422"
)

func adoptionSettings() map[string]string {
	return map[string]string{
		adoptionMarker: "installed",
		"hash_id_salt": adoptionHashSalt,
		"secret_key":   adoptionSigningKey,
		"siteID":       adoptionSiteID,
	}
}

// Inspect actual Ent SQL above database/sql so a write attempt cannot be
// swallowed by the validator and mistaken for a successful read-only check.
type adoptionReadOnlyDriver struct {
	dialect.Driver
	testing *testing.T
	reads   int
}

func (d *adoptionReadOnlyDriver) Exec(ctx context.Context, query string, args, result any) error {
	d.testing.Errorf("startup validation attempted SQL Exec: %s", query)
	return d.Driver.Exec(ctx, query, args, result)
}

func (d *adoptionReadOnlyDriver) Query(ctx context.Context, query string, args, result any) error {
	if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(query)), "SELECT ") {
		d.testing.Errorf("startup validation issued a non-SELECT query: %s", query)
	}
	d.reads++
	return d.Driver.Query(ctx, query, args, result)
}

func adoptionSQLite(t *testing.T, createSchema bool, rows map[string]string) string {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "adoption.db")
	driver, err := entsql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	client := ent.NewClient(ent.Driver(driver))
	t.Cleanup(func() { _ = client.Close() })
	if createSchema {
		if err := client.Schema.Create(ctx); err != nil {
			t.Fatal(err)
		}
		for name, value := range rows {
			if err := client.Setting.Create().SetName(name).SetValue(value).Exec(ctx); err != nil {
				t.Fatal(err)
			}
		}
	} else if err := driver.DB().PingContext(ctx); err != nil {
		// Open the real empty database without creating a settings table.
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func adoptionReadOnlyClient(t *testing.T, path string) (*ent.Client, *adoptionReadOnlyDriver) {
	t.Helper()
	driver, err := entsql.Open("sqlite3", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	trace := &adoptionReadOnlyDriver{Driver: driver, testing: t}
	client := ent.NewClient(ent.Driver(trace))
	t.Cleanup(func() { _ = client.Close() })
	return client, trace
}

func TestValidateExistingDBSchemaReadOnly(t *testing.T) {
	tests := []struct {
		name        string
		emptyDB     bool
		overrides   map[string]string
		missing     string
		shouldAllow bool
	}{
		{name: "exact version", shouldAllow: true},
		{name: "prior installations", overrides: map[string]string{DBVersionPrefix + "4.1.0": "installed"}, shouldAllow: true},
		{name: "absent settings table", emptyDB: true},
		{name: "absent version", missing: adoptionMarker},
		{name: "only older version", missing: adoptionMarker, overrides: map[string]string{DBVersionPrefix + "4.1.0": "installed"}},
		{name: "staged version marker", overrides: map[string]string{adoptionMarker: "pending"}},
		{name: "malformed version marker", overrides: map[string]string{DBVersionPrefix + "invalid": "installed"}},
		{name: "later version marker", overrides: map[string]string{DBVersionPrefix + "4.3.1": "installed"}},
		{name: "same version of foreign edition", overrides: map[string]string{adoptionMarker + "-pro": "installed"}},
		{name: "older version of foreign edition", overrides: map[string]string{DBVersionPrefix + "4.1.0-pro": "installed"}},
		{name: "absent salt", missing: "hash_id_salt"},
		{name: "blank salt", overrides: map[string]string{"hash_id_salt": " \t\r\n"}},
		{name: "absent signing key", missing: "secret_key"},
		{name: "blank signing key", overrides: map[string]string{"secret_key": " \t\r\n"}},
		{name: "absent site ID", missing: "siteID"},
		{name: "blank site ID", overrides: map[string]string{"siteID": " \t\r\n"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rows := adoptionSettings()
			for name, value := range tc.overrides {
				rows[name] = value
			}
			delete(rows, tc.missing)
			path := adoptionSQLite(t, !tc.emptyDB, rows)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			client, trace := adoptionReadOnlyClient(t, path)
			checked := ValidateExistingDBSchema(context.Background(), client, adoptionDatabaseVersion)
			if (checked == nil) != tc.shouldAllow {
				t.Errorf("validation availability = %t, want %t (err: %v)", checked == nil, tc.shouldAllow, checked)
			}
			if checked != nil {
				for _, identity := range []string{adoptionHashSalt, adoptionSigningKey, adoptionSiteID} {
					if strings.Contains(checked.Error(), identity) {
						t.Error("startup error exposed an existing site identity value")
					}
				}
			}
			if trace.reads == 0 {
				t.Error("validator made no real database query")
			}
			if err := client.Close(); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Error("startup validation changed the existing SQLite database")
			}
		})
	}
}

func TestValidateExistingDBSchemaQueryFailures(t *testing.T) {
	path := adoptionSQLite(t, true, adoptionSettings())
	t.Run("already canceled", func(t *testing.T) {
		client, _ := adoptionReadOnlyClient(t, path)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := ValidateExistingDBSchema(ctx, client, adoptionDatabaseVersion); err == nil {
			t.Fatal("canceled schema read was accepted")
		}
	})
	t.Run("closed database", func(t *testing.T) {
		client, trace := adoptionReadOnlyClient(t, path)
		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		if err := ValidateExistingDBSchema(context.Background(), client, adoptionDatabaseVersion); err == nil {
			t.Fatal("closed database was accepted")
		}
		if trace.reads == 0 {
			t.Fatal("validator did not attempt the failed database query")
		}
	})
}

func TestValidateExistingDBSchemaIdentityOverride(t *testing.T) {
	path := adoptionSQLite(t, true, adoptionSettings())
	ctx := context.Background()
	for _, setting := range []struct{ key, value string }{
		{"hash_id_salt", adoptionHashSalt},
		{"secret_key", adoptionSigningKey},
		{"siteID", adoptionSiteID},
	} {
		t.Run(setting.key, func(t *testing.T) {
			client, _ := adoptionReadOnlyClient(t, path)
			envKey := "CR_SETTING_" + setting.key
			for _, override := range []string{setting.value, "synthetic-different-runtime-identity", ""} {
				t.Setenv(envKey, override)
				err := ValidateExistingDBSchema(ctx, client, adoptionDatabaseVersion)
				if err == nil {
					t.Fatal("runtime identity override was accepted (must read identity only from the database)")
				}
				if strings.Contains(err.Error(), setting.value) || (override != "" && strings.Contains(err.Error(), override)) {
					t.Fatal("validation error exposed a database or override identity value")
				}
			}
		})
	}
}
