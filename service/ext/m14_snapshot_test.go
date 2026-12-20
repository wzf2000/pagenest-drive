package ext

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/pkg/security/riskcontrol"
)

func TestM14_SensitiveKeyDetectionAndNestedScrub(t *testing.T) {
	for _, k := range []string{
		"smtp_password",
		"ext_ai_api_key",
		"access_key",
		"secret_key",
		"client_secret",
		"webhook_token",
		"private_pem",
		"db_credential",
		"auth_header_val",
		"signing_secret",
	} {
		require.True(t, IsSensitiveConfigKey(k), "expected %q to be detected as sensitive", k)
	}
	for _, k := range []string{
		"siteName",
		"siteURL",
		"default_theme",
		"max_storage",
		"file_name_rule",
	} {
		require.False(t, IsSensitiveConfigKey(k), "expected %q to remain non-sensitive", k)
	}

	nested := scrubNestedMap(map[string]any{
		"chunk_size": 1024,
		"nested": map[string]any{
			"api_token": "SECRET_NESTED_TOKEN",
			"region":    "ap-shanghai",
		},
		"empty_secret": "",
	})
	require.Equal(t, float64(1024), nested["chunk_size"])
	require.Nil(t, nested["empty_secret"])
	sub, ok := nested["nested"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "ap-shanghai", sub["region"])
	require.Equal(t, map[string]any{"redacted": true}, sub["api_token"])
}

func TestM14_DiffConfigSnapshotsCoversAllModules(t *testing.T) {
	v1 := "Old Title"
	v2 := "New Title"
	base := &ConfigSnapshot{
		SnapshotFormat: 1,
		SchemaVersion:  "milestone-11a",
		AppVersion:     "4.3.0",
		Modules: ConfigSnapshotModules{
			SiteSettings: []SnapshotSettingEntry{
				{Name: "siteName", Value: &v1, Redacted: false},
				{Name: "smtp_password", Redacted: true},
				{Name: "obsolete_flag", Value: &v1, Redacted: false},
			},
			StoragePolicies: []SnapshotStoragePolicy{
				{ID: 1, Name: "Local", Type: "local", MaxSize: 100},
			},
			Webhooks: []SnapshotWebhook{
				{ID: 10, Name: "Hook A", URL: "https://a.example", Enabled: true, HasSecret: true, SecretRedacted: true},
			},
			RiskControl: &riskcontrol.Config{HotlinkEnabled: false, BulkMaxDownloads: 50},
		},
	}
	cur := &ConfigSnapshot{
		SnapshotFormat: 1,
		SchemaVersion:  "milestone-11a",
		AppVersion:     "4.3.0",
		Modules: ConfigSnapshotModules{
			SiteSettings: []SnapshotSettingEntry{
				{Name: "siteName", Value: &v2, Redacted: false},
				{Name: "smtp_password", Redacted: true},
				{Name: "fresh_flag", Value: &v2, Redacted: false},
			},
			StoragePolicies: []SnapshotStoragePolicy{
				{ID: 1, Name: "Local", Type: "local", MaxSize: 200},
				{ID: 2, Name: "Archive", Type: "s3", MaxSize: 500},
			},
			Webhooks: []SnapshotWebhook{
				{ID: 10, Name: "Hook A", URL: "https://a.example", Enabled: true, HasSecret: true, SecretRedacted: true},
			},
			RiskControl: &riskcontrol.Config{HotlinkEnabled: true, BulkMaxDownloads: 50},
		},
	}

	diff := DiffConfigSnapshots(base, cur)
	// Added: fresh_flag, Archive policy = 2
	// Modified: siteName, Local policy, risk_control = 3
	// Removed: obsolete_flag = 1
	// Unchanged: smtp_password (both redacted), Hook A = 2
	require.Equal(t, 2, diff.Summary.Added)
	require.Equal(t, 3, diff.Summary.Modified)
	require.Equal(t, 1, diff.Summary.Removed)
	require.Equal(t, 2, diff.Summary.Unchanged)

	// Verify dialect normalization helper.
	require.Equal(t, "sqlite", normalizeDialectName("sqlite3"))
	require.Equal(t, "mysql", normalizeDialectName("mysql"))
	require.Equal(t, "postgres", normalizeDialectName("postgres"))
}
