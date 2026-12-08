package conf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
)

func TestRequireExistingSchemaConfig(t *testing.T) {
	cases := []struct {
		name    string
		line    string
		env     string
		want    bool
		invalid bool
	}{
		{name: "optional for fresh installs"},
		{name: "enabled", line: "RequireExistingSchema = true", want: true},
		{name: "disabled", line: "RequireExistingSchema = false"},
		{name: "invalid cannot silently migrate", line: "RequireExistingSchema = treu", invalid: true},
		{name: "blank cannot silently migrate", line: "RequireExistingSchema =", invalid: true},
		{name: "environment is also validated", line: "RequireExistingSchema = true", env: "treu", invalid: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("CR_CONF_Database.RequireExistingSchema", tc.env)
			}
			path := filepath.Join(t.TempDir(), "conf.ini")
			if err := os.WriteFile(path, []byte("[Database]\n"+tc.line+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			config, err := NewIniConfigProvider(path, logging.NewConsoleLogger(logging.LevelError))
			if tc.invalid {
				if err == nil || !strings.Contains(err.Error(), "Database.RequireExistingSchema") {
					t.Fatalf("expected a strict boolean error; got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := config.Database().RequireExistingSchema; got != tc.want {
				t.Fatalf("RequireExistingSchema = %t, want %t", got, tc.want)
			}
		})
	}
}
