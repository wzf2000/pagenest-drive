package ext

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/group"
	entsetting "github.com/wzf2000/pagenest-drive/ent/setting"
	"github.com/wzf2000/pagenest-drive/ent/smartview"
	"github.com/wzf2000/pagenest-drive/ent/storagepolicy"
	"github.com/wzf2000/pagenest-drive/ent/webhook"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/security/riskcontrol"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	// SnapshotFormatVersion identifies the structural version of exported config snapshots.
	SnapshotFormatVersion = 1
	// MaxSnapshotUploadBytes bounds the read-only diff upload payload to 5 MiB.
	MaxSnapshotUploadBytes = 5 << 20
)

var sensitiveKeySubstrings = []string{
	"secret",
	"key",
	"token",
	"password",
	"private",
	"credential",
	"passphrase",
	"smtp_pass",
	"auth_header",
	"cookie",
	"jwt",
	"signing",
}

type (
	// ConfigSnapshot is a read-only, secret-redacted configuration export.
	// It strictly excludes user credentials/password hashes, active sessions, PATs,
	// and Zero-Knowledge Vault records.
	ConfigSnapshot struct {
		SnapshotFormat int                   `json:"snapshot_format"`
		SchemaVersion  string                `json:"schema_version"`
		AppVersion     string                `json:"app_version"`
		ExportedAt     string                `json:"exported_at"`
		Modules        ConfigSnapshotModules `json:"modules"`
	}

	ConfigSnapshotModules struct {
		SiteSettings      []SnapshotSettingEntry    `json:"site_settings"`
		StoragePolicies   []SnapshotStoragePolicy   `json:"storage_policies"`
		Groups            []SnapshotGroup           `json:"groups"`
		SmartViews        []SnapshotSmartView       `json:"smart_views"`
		FolderFilingRules []SnapshotFilingRule      `json:"folder_filing_rules"`
		LifecyclePolicies []SnapshotLifecyclePolicy `json:"lifecycle_policies"`
		Webhooks          []SnapshotWebhook         `json:"webhooks"`
		RiskControl       *riskcontrol.Config       `json:"risk_control"`
	}

	SnapshotSettingEntry struct {
		Name     string  `json:"name"`
		Value    *string `json:"value,omitempty"`
		Redacted bool    `json:"redacted"`
	}

	SnapshotStoragePolicy struct {
		ID                  int            `json:"id"`
		Name                string         `json:"name"`
		Type                string         `json:"type"`
		Server              string         `json:"server,omitempty"`
		BucketName          string         `json:"bucket_name,omitempty"`
		IsPrivate           bool           `json:"is_private"`
		MaxSize             int64          `json:"max_size"`
		DirNameRule         string         `json:"dir_name_rule,omitempty"`
		FileNameRule        string         `json:"file_name_rule,omitempty"`
		NodeID              int            `json:"node_id,omitempty"`
		Settings            map[string]any `json:"settings,omitempty"`
		HasAccessKey        bool           `json:"has_access_key"`
		HasSecretKey        bool           `json:"has_secret_key"`
		CredentialsRedacted bool           `json:"credentials_redacted"`
	}

	SnapshotGroup struct {
		ID              int            `json:"id"`
		Name            string         `json:"name"`
		MaxStorage      int64          `json:"max_storage"`
		SpeedLimit      int            `json:"speed_limit"`
		StoragePolicyID int            `json:"storage_policy_id,omitempty"`
		Settings        map[string]any `json:"settings,omitempty"`
	}

	SnapshotSmartView struct {
		ID        int            `json:"id"`
		UserID    int            `json:"user_id"`
		Name      string         `json:"name"`
		Icon      string         `json:"icon,omitempty"`
		Color     string         `json:"color,omitempty"`
		Pinned    bool           `json:"pinned"`
		SortOrder int            `json:"sort_order"`
		Query     map[string]any `json:"query,omitempty"`
	}

	SnapshotFilingRule struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		FolderURI      string `json:"folder_uri"`
		Enabled        bool   `json:"enabled"`
		Priority       int    `json:"priority"`
		ExtensionsJSON string `json:"extensions_json"`
		NamePattern    string `json:"name_pattern,omitempty"`
		TargetTemplate string `json:"target_template"`
	}

	SnapshotLifecyclePolicy struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Enabled      bool   `json:"enabled"`
		RuleType     string `json:"rule_type"`
		ScheduleCron string `json:"schedule_cron,omitempty"`
		FilterJSON   string `json:"filter_json"`
	}

	SnapshotWebhook struct {
		ID             int      `json:"id"`
		Name           string   `json:"name"`
		URL            string   `json:"url"`
		Events         []string `json:"events,omitempty"`
		Enabled        bool     `json:"enabled"`
		MaxRetries     int      `json:"max_retries"`
		HasSecret      bool     `json:"has_secret"`
		SecretRedacted bool     `json:"secret_redacted"`
	}

	SnapshotFieldChange struct {
		Field  string `json:"field"`
		Before any    `json:"before,omitempty"`
		After  any    `json:"after,omitempty"`
	}

	SnapshotDiffItem struct {
		Key    string                `json:"key"`
		Label  string                `json:"label"`
		Change string                `json:"change"` // added | modified | removed
		Fields []SnapshotFieldChange `json:"fields,omitempty"`
	}

	SnapshotModuleDiff struct {
		Module    string             `json:"module"`
		Added     int                `json:"added"`
		Modified  int                `json:"modified"`
		Removed   int                `json:"removed"`
		Unchanged int                `json:"unchanged"`
		Items     []SnapshotDiffItem `json:"items"`
	}

	SnapshotDiffSummary struct {
		Added     int `json:"added"`
		Modified  int `json:"modified"`
		Removed   int `json:"removed"`
		Unchanged int `json:"unchanged"`
	}

	SnapshotDiffResponse struct {
		BaselineExportedAt    string               `json:"baseline_exported_at,omitempty"`
		BaselineSchemaVersion string               `json:"baseline_schema_version,omitempty"`
		BaselineAppVersion    string               `json:"baseline_app_version,omitempty"`
		CurrentExportedAt     string               `json:"current_exported_at"`
		CurrentSchemaVersion  string               `json:"current_schema_version"`
		CurrentAppVersion     string               `json:"current_app_version"`
		Summary               SnapshotDiffSummary  `json:"summary"`
		Modules               []SnapshotModuleDiff `json:"modules"`
	}

	SnapshotTableStat struct {
		Table     string `json:"table"`
		Count     int64  `json:"count"`
		Available bool   `json:"available"`
	}

	SnapshotStoragePolicyStat struct {
		ID          int    `json:"id"`
		Name        string `json:"name"`
		Type        string `json:"type"`
		MaxSize     int64  `json:"max_size"`
		EntityCount int64  `json:"entity_count"`
		TotalBytes  int64  `json:"total_bytes"`
	}

	SnapshotHealthResponse struct {
		Status                string                      `json:"status"` // ok | degraded
		Dialect               string                      `json:"dialect"`
		DBVersion             string                      `json:"db_version,omitempty"`
		SchemaVersion         string                      `json:"schema_version"`
		ExpectedSchemaVersion string                      `json:"expected_schema_version"`
		SchemaUpToDate        bool                        `json:"schema_up_to_date"`
		IntegrityCheck        string                      `json:"integrity_check"`
		IntegrityOK           bool                        `json:"integrity_ok"`
		GoVersion             string                      `json:"go_version"`
		AppVersion            string                      `json:"app_version"`
		CheckedAt             string                      `json:"checked_at"`
		TotalTrackedBytes     int64                       `json:"total_tracked_bytes"`
		Tables                []SnapshotTableStat         `json:"tables"`
		StoragePolicies       []SnapshotStoragePolicyStat `json:"storage_policies"`
	}
)

// IsSensitiveConfigKey returns true when a configuration key may carry secrets or credentials.
func IsSensitiveConfigKey(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, sub := range sensitiveKeySubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

func scrubNestedMap(src any) map[string]any {
	if src == nil {
		return nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	if len(m) == 0 {
		return nil
	}
	scrubbed := scrubAnyValue(m)
	if out, ok := scrubbed.(map[string]any); ok {
		return out
	}
	return nil
}

func scrubAnyValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			if IsSensitiveConfigKey(k) {
				if val != nil && val != "" {
					out[k] = map[string]any{"redacted": true}
				} else {
					out[k] = nil
				}
				continue
			}
			out[k] = scrubAnyValue(val)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = scrubAnyValue(elem)
		}
		return out
	default:
		return v
	}
}

func normalizeDialectName(d string) string {
	switch strings.ToLower(strings.TrimSpace(d)) {
	case dialect.SQLite, "sqlite":
		return "sqlite"
	case dialect.MySQL, "mariadb":
		return "mysql"
	case dialect.Postgres, "postgresql":
		return "postgres"
	default:
		return strings.ToLower(strings.TrimSpace(d))
	}
}

func buildSnapshotData(ctx context.Context, dep dependency.Dep) (*ConfigSnapshot, error) {
	db := dep.DBClient()
	if db == nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Database client unavailable", nil)
	}

	// 1. Site settings (redacting sensitive keys; risk control exported in its own module).
	settingsRows, err := db.Setting.Query().Order(ent.Asc(entsetting.FieldName)).All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query site settings", err)
	}
	siteSettings := make([]SnapshotSettingEntry, 0, len(settingsRows))
	schemaVersion := ""
	for _, s := range settingsRows {
		if s.Name == inventory.SchemaRevisionSettingName {
			schemaVersion = s.Value
		}
		if s.Name == riskcontrol.SettingKeyRiskControl {
			continue
		}
		if IsSensitiveConfigKey(s.Name) {
			siteSettings = append(siteSettings, SnapshotSettingEntry{
				Name:     s.Name,
				Value:    nil,
				Redacted: true,
			})
			continue
		}
		valCopy := s.Value
		siteSettings = append(siteSettings, SnapshotSettingEntry{
			Name:     s.Name,
			Value:    &valCopy,
			Redacted: false,
		})
	}
	if schemaVersion == "" {
		schemaVersion = inventory.CurrentSchemaRevision
	}

	// 2. Storage policies (strictly redact access_key & secret_key and nested secret keys).
	policyRows, err := db.StoragePolicy.Query().Order(ent.Asc(storagepolicy.FieldID)).All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query storage policies", err)
	}
	policies := make([]SnapshotStoragePolicy, 0, len(policyRows))
	for _, p := range policyRows {
		hasAK := strings.TrimSpace(p.AccessKey) != ""
		hasSK := strings.TrimSpace(p.SecretKey) != ""
		policies = append(policies, SnapshotStoragePolicy{
			ID:                  p.ID,
			Name:                p.Name,
			Type:                p.Type,
			Server:              p.Server,
			BucketName:          p.BucketName,
			IsPrivate:           p.IsPrivate,
			MaxSize:             p.MaxSize,
			DirNameRule:         p.DirNameRule,
			FileNameRule:        p.FileNameRule,
			NodeID:              p.NodeID,
			Settings:            scrubNestedMap(p.Settings),
			HasAccessKey:        hasAK,
			HasSecretKey:        hasSK,
			CredentialsRedacted: hasAK || hasSK,
		})
	}

	// 3. Groups (quotas and scrubbed group settings).
	groupRows, err := db.Group.Query().Order(ent.Asc(group.FieldID)).All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query groups", err)
	}
	groups := make([]SnapshotGroup, 0, len(groupRows))
	for _, g := range groupRows {
		groups = append(groups, SnapshotGroup{
			ID:              g.ID,
			Name:            g.Name,
			MaxStorage:      g.MaxStorage,
			SpeedLimit:      g.SpeedLimit,
			StoragePolicyID: g.StoragePolicyID,
			Settings:        scrubNestedMap(g.Settings),
		})
	}

	// 4. Smart views.
	svRows, err := db.SmartView.Query().Order(ent.Asc(smartview.FieldID)).All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query smart views", err)
	}
	smartViews := make([]SnapshotSmartView, 0, len(svRows))
	for _, sv := range svRows {
		smartViews = append(smartViews, SnapshotSmartView{
			ID:        sv.ID,
			UserID:    sv.UserID,
			Name:      sv.Name,
			Icon:      sv.Icon,
			Color:     sv.Color,
			Pinned:    sv.Pinned,
			SortOrder: sv.SortOrder,
			Query:     scrubNestedMap(sv.Query),
		})
	}

	// 5. Folder filing rules (optional additive table; gracefully empty if absent).
	filingRules := listAllFilingRulesForSnapshot(ctx, db)

	// 6. Lifecycle policies (optional additive table; gracefully empty if absent).
	lifecyclePolicies := listAllLifecyclePoliciesForSnapshot(ctx, db)

	// 7. Webhooks (strictly redact signing secret).
	webhookRows, err := db.Webhook.Query().Order(ent.Asc(webhook.FieldID)).All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query webhooks", err)
	}
	webhooks := make([]SnapshotWebhook, 0, len(webhookRows))
	for _, wh := range webhookRows {
		hasSecret := strings.TrimSpace(wh.Secret) != ""
		eventsCopy := make([]string, len(wh.Events))
		copy(eventsCopy, wh.Events)
		webhooks = append(webhooks, SnapshotWebhook{
			ID:             wh.ID,
			Name:           wh.Name,
			URL:            wh.URL,
			Events:         eventsCopy,
			Enabled:        wh.Enabled,
			MaxRetries:     wh.MaxRetries,
			HasSecret:      hasSecret,
			SecretRedacted: hasSecret,
		})
	}

	// 8. Risk-control config (anti-hotlink & bulk-download rules).
	riskCfg := riskcontrol.LoadConfig(ctx, dep.SettingClient(), db)

	return &ConfigSnapshot{
		SnapshotFormat: SnapshotFormatVersion,
		SchemaVersion:  schemaVersion,
		AppVersion:     constants.BackendVersion,
		ExportedAt:     time.Now().UTC().Format(time.RFC3339),
		Modules: ConfigSnapshotModules{
			SiteSettings:      siteSettings,
			StoragePolicies:   policies,
			Groups:            groups,
			SmartViews:        smartViews,
			FolderFilingRules: filingRules,
			LifecyclePolicies: lifecyclePolicies,
			Webhooks:          webhooks,
			RiskControl:       &riskCfg,
		},
	}, nil
}

func listAllFilingRulesForSnapshot(ctx context.Context, db *ent.Client) []SnapshotFilingRule {
	out := make([]SnapshotFilingRule, 0)
	rows, err := db.QueryContext(
		ctx,
		`SELECT id, name, folder_uri, enabled, priority, extensions_json, name_pattern, target_template FROM folder_filing_rules ORDER BY id ASC`,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var r SnapshotFilingRule
		var enabledVal any
		if err := rows.Scan(&r.ID, &r.Name, &r.FolderURI, &enabledVal, &r.Priority, &r.ExtensionsJSON, &r.NamePattern, &r.TargetTemplate); err != nil {
			continue
		}
		r.Enabled = scanDBBool(enabledVal)
		out = append(out, r)
	}
	return out
}

func listAllLifecyclePoliciesForSnapshot(ctx context.Context, db *ent.Client) []SnapshotLifecyclePolicy {
	out := make([]SnapshotLifecyclePolicy, 0)
	rows, err := db.QueryContext(
		ctx,
		`SELECT id, name, enabled, rule_type, schedule_cron, filter_json FROM lifecycle_policies ORDER BY id ASC`,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var p SnapshotLifecyclePolicy
		var enabledVal any
		if err := rows.Scan(&p.ID, &p.Name, &enabledVal, &p.RuleType, &p.ScheduleCron, &p.FilterJSON); err != nil {
			continue
		}
		p.Enabled = scanDBBool(enabledVal)
		out = append(out, p)
	}
	return out
}

func scanDBBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case int64:
		return t != 0
	case int:
		return t != 0
	case uint64:
		return t != 0
	case []byte:
		s := strings.TrimSpace(string(t))
		return s == "1" || strings.EqualFold(s, "true") || strings.EqualFold(s, "t")
	case string:
		s := strings.TrimSpace(t)
		return s == "1" || strings.EqualFold(s, "true") || strings.EqualFold(s, "t")
	default:
		return false
	}
}

// ExportConfigSnapshot produces a sanitized, read-only configuration snapshot and records an audit event.
func ExportConfigSnapshot(ctx context.Context, actor *ent.User) (*ConfigSnapshot, error) {
	dep := dependency.FromContext(ctx)
	snap, err := buildSnapshotData(ctx, dep)
	if err != nil {
		return nil, err
	}

	var actorID *int
	actorEmail := ""
	if actor != nil {
		id := actor.ID
		actorID = &id
		actorEmail = actor.Email
	}
	RecordAudit(ctx, audit.Entry{
		ActorUserID: actorID,
		ActorEmail:  actorEmail,
		Category:    "admin",
		Action:      "admin.snapshot_exported",
		TargetType:  "snapshot",
		TargetID:    "config",
		Outcome:     "success",
		Details: map[string]any{
			"schema_version":     snap.SchemaVersion,
			"settings_count":     len(snap.Modules.SiteSettings),
			"policies_count":     len(snap.Modules.StoragePolicies),
			"groups_count":       len(snap.Modules.Groups),
			"smart_views_count":  len(snap.Modules.SmartViews),
			"filing_rules_count": len(snap.Modules.FolderFilingRules),
			"lifecycle_count":    len(snap.Modules.LifecyclePolicies),
			"webhooks_count":     len(snap.Modules.Webhooks),
		},
	})
	return snap, nil
}

// ParseAndDiffConfigSnapshot validates an uploaded baseline snapshot JSON and diffs it read-only against live config.
func ParseAndDiffConfigSnapshot(ctx context.Context, raw []byte) (*SnapshotDiffResponse, error) {
	if len(raw) == 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Snapshot JSON payload is empty", nil)
	}
	if len(raw) > MaxSnapshotUploadBytes {
		return nil, serializer.NewError(serializer.CodeParamErr, "Snapshot JSON exceeds 5 MiB limit", nil)
	}
	var baseline ConfigSnapshot
	if err := json.Unmarshal(raw, &baseline); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid snapshot JSON format", err)
	}
	if baseline.SnapshotFormat != SnapshotFormatVersion {
		return nil, serializer.NewError(
			serializer.CodeParamErr,
			fmt.Sprintf("Unsupported snapshot_format: %d (expected %d)", baseline.SnapshotFormat, SnapshotFormatVersion),
			nil,
		)
	}
	if baseline.SchemaVersion == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Snapshot is missing schema_version", nil)
	}

	dep := dependency.FromContext(ctx)
	current, err := buildSnapshotData(ctx, dep)
	if err != nil {
		return nil, err
	}
	return DiffConfigSnapshots(&baseline, current), nil
}

// DiffConfigSnapshots performs a deterministic, read-only structural diff between two snapshots.
func DiffConfigSnapshots(baseline, current *ConfigSnapshot) *SnapshotDiffResponse {
	modules := []SnapshotModuleDiff{
		diffSettingsModule(baseline.Modules.SiteSettings, current.Modules.SiteSettings),
		diffRecordModule("storage_policies", indexStoragePolicies(baseline.Modules.StoragePolicies), indexStoragePolicies(current.Modules.StoragePolicies)),
		diffRecordModule("groups", indexGroups(baseline.Modules.Groups), indexGroups(current.Modules.Groups)),
		diffRecordModule("smart_views", indexSmartViews(baseline.Modules.SmartViews), indexSmartViews(current.Modules.SmartViews)),
		diffRecordModule("folder_filing_rules", indexFilingRules(baseline.Modules.FolderFilingRules), indexFilingRules(current.Modules.FolderFilingRules)),
		diffRecordModule("lifecycle_policies", indexLifecyclePolicies(baseline.Modules.LifecyclePolicies), indexLifecyclePolicies(current.Modules.LifecyclePolicies)),
		diffRecordModule("webhooks", indexWebhooks(baseline.Modules.Webhooks), indexWebhooks(current.Modules.Webhooks)),
		diffRiskControlModule(baseline.Modules.RiskControl, current.Modules.RiskControl),
	}

	var summary SnapshotDiffSummary
	for _, m := range modules {
		summary.Added += m.Added
		summary.Modified += m.Modified
		summary.Removed += m.Removed
		summary.Unchanged += m.Unchanged
	}

	return &SnapshotDiffResponse{
		BaselineExportedAt:    baseline.ExportedAt,
		BaselineSchemaVersion: baseline.SchemaVersion,
		BaselineAppVersion:    baseline.AppVersion,
		CurrentExportedAt:     current.ExportedAt,
		CurrentSchemaVersion:  current.SchemaVersion,
		CurrentAppVersion:     current.AppVersion,
		Summary:               summary,
		Modules:               modules,
	}
}

func diffSettingsModule(baseList, curList []SnapshotSettingEntry) SnapshotModuleDiff {
	baseMap := make(map[string]SnapshotSettingEntry, len(baseList))
	for _, e := range baseList {
		baseMap[e.Name] = e
	}
	curMap := make(map[string]SnapshotSettingEntry, len(curList))
	for _, e := range curList {
		curMap[e.Name] = e
	}
	keys := unionSortedKeys(baseMap, curMap)
	diff := SnapshotModuleDiff{Module: "site_settings", Items: make([]SnapshotDiffItem, 0)}

	for _, k := range keys {
		b, inBase := baseMap[k]
		c, inCur := curMap[k]
		if !inBase && inCur {
			diff.Added++
			afterVal := any(safeSettingVal(c))
			diff.Items = append(diff.Items, SnapshotDiffItem{
				Key:    k,
				Label:  k,
				Change: "added",
				Fields: []SnapshotFieldChange{{Field: "value", After: afterVal}},
			})
			continue
		}
		if inBase && !inCur {
			diff.Removed++
			beforeVal := any(safeSettingVal(b))
			diff.Items = append(diff.Items, SnapshotDiffItem{
				Key:    k,
				Label:  k,
				Change: "removed",
				Fields: []SnapshotFieldChange{{Field: "value", Before: beforeVal}},
			})
			continue
		}
		// Never treat two redacted entries as modified or reveal secrets.
		if b.Redacted && c.Redacted {
			diff.Unchanged++
			continue
		}
		if b.Redacted != c.Redacted || safeSettingVal(b) != safeSettingVal(c) {
			diff.Modified++
			diff.Items = append(diff.Items, SnapshotDiffItem{
				Key:    k,
				Label:  k,
				Change: "modified",
				Fields: []SnapshotFieldChange{{
					Field:  "value",
					Before: safeSettingVal(b),
					After:  safeSettingVal(c),
				}},
			})
			continue
		}
		diff.Unchanged++
	}
	return diff
}

func safeSettingVal(e SnapshotSettingEntry) string {
	if e.Redacted {
		return "[REDACTED]"
	}
	if e.Value == nil {
		return ""
	}
	return *e.Value
}

type indexedRecord struct {
	label string
	data  map[string]any
}

func toNormalizedMap(v any) map[string]any {
	raw, err := json.Marshal(v)
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return map[string]any{}
	}
	return m
}

func indexStoragePolicies(list []SnapshotStoragePolicy) map[string]indexedRecord {
	out := make(map[string]indexedRecord, len(list))
	for _, item := range list {
		out[strconv.Itoa(item.ID)] = indexedRecord{label: item.Name, data: toNormalizedMap(item)}
	}
	return out
}

func indexGroups(list []SnapshotGroup) map[string]indexedRecord {
	out := make(map[string]indexedRecord, len(list))
	for _, item := range list {
		out[strconv.Itoa(item.ID)] = indexedRecord{label: item.Name, data: toNormalizedMap(item)}
	}
	return out
}

func indexSmartViews(list []SnapshotSmartView) map[string]indexedRecord {
	out := make(map[string]indexedRecord, len(list))
	for _, item := range list {
		out[strconv.Itoa(item.ID)] = indexedRecord{label: item.Name, data: toNormalizedMap(item)}
	}
	return out
}

func indexFilingRules(list []SnapshotFilingRule) map[string]indexedRecord {
	out := make(map[string]indexedRecord, len(list))
	for _, item := range list {
		out[item.ID] = indexedRecord{label: item.Name, data: toNormalizedMap(item)}
	}
	return out
}

func indexLifecyclePolicies(list []SnapshotLifecyclePolicy) map[string]indexedRecord {
	out := make(map[string]indexedRecord, len(list))
	for _, item := range list {
		out[item.ID] = indexedRecord{label: item.Name, data: toNormalizedMap(item)}
	}
	return out
}

func indexWebhooks(list []SnapshotWebhook) map[string]indexedRecord {
	out := make(map[string]indexedRecord, len(list))
	for _, item := range list {
		out[strconv.Itoa(item.ID)] = indexedRecord{label: item.Name, data: toNormalizedMap(item)}
	}
	return out
}

func diffRiskControlModule(baseCfg, curCfg *riskcontrol.Config) SnapshotModuleDiff {
	baseMap := make(map[string]indexedRecord)
	curMap := make(map[string]indexedRecord)
	if baseCfg != nil {
		baseMap["risk_control"] = indexedRecord{label: "Risk Control Policy", data: toNormalizedMap(baseCfg)}
	}
	if curCfg != nil {
		curMap["risk_control"] = indexedRecord{label: "Risk Control Policy", data: toNormalizedMap(curCfg)}
	}
	return diffRecordModule("risk_control", baseMap, curMap)
}

func diffRecordModule(module string, baseMap, curMap map[string]indexedRecord) SnapshotModuleDiff {
	keys := unionSortedKeys(baseMap, curMap)
	diff := SnapshotModuleDiff{Module: module, Items: make([]SnapshotDiffItem, 0)}
	for _, k := range keys {
		b, inBase := baseMap[k]
		c, inCur := curMap[k]
		if !inBase && inCur {
			diff.Added++
			diff.Items = append(diff.Items, SnapshotDiffItem{
				Key:    k,
				Label:  c.label,
				Change: "added",
				Fields: buildAddedFields(c.data),
			})
			continue
		}
		if inBase && !inCur {
			diff.Removed++
			diff.Items = append(diff.Items, SnapshotDiffItem{
				Key:    k,
				Label:  b.label,
				Change: "removed",
				Fields: buildRemovedFields(b.data),
			})
			continue
		}
		changes := diffFlatFields(b.data, c.data)
		if len(changes) == 0 {
			diff.Unchanged++
			continue
		}
		diff.Modified++
		label := c.label
		if label == "" {
			label = b.label
		}
		diff.Items = append(diff.Items, SnapshotDiffItem{
			Key:    k,
			Label:  label,
			Change: "modified",
			Fields: changes,
		})
	}
	return diff
}

func diffFlatFields(baseMap, curMap map[string]any) []SnapshotFieldChange {
	keys := unionSortedKeys(baseMap, curMap)
	out := make([]SnapshotFieldChange, 0)
	for _, f := range keys {
		bv, inB := baseMap[f]
		cv, inC := curMap[f]
		if inB == inC && reflect.DeepEqual(bv, cv) {
			continue
		}
		out = append(out, SnapshotFieldChange{
			Field:  f,
			Before: bv,
			After:  cv,
		})
	}
	return out
}

func buildAddedFields(data map[string]any) []SnapshotFieldChange {
	keys := make([]string, 0, len(data))
	for k := range data {
		if k == "id" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]SnapshotFieldChange, 0, len(keys))
	for _, k := range keys {
		if data[k] == nil || data[k] == "" {
			continue
		}
		out = append(out, SnapshotFieldChange{Field: k, After: data[k]})
	}
	return out
}

func buildRemovedFields(data map[string]any) []SnapshotFieldChange {
	keys := make([]string, 0, len(data))
	for k := range data {
		if k == "id" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]SnapshotFieldChange, 0, len(keys))
	for _, k := range keys {
		if data[k] == nil || data[k] == "" {
			continue
		}
		out = append(out, SnapshotFieldChange{Field: k, Before: data[k]})
	}
	return out
}

func unionSortedKeys[V any](a, b map[string]V) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		seen[k] = struct{}{}
	}
	for k := range b {
		seen[k] = struct{}{}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// GetAdminSnapshotHealth runs read-only database integrity, schema revision, core table count,
// and storage policy capacity summaries. Zero-knowledge vault tables are intentionally excluded.
func GetAdminSnapshotHealth(ctx context.Context) (*SnapshotHealthResponse, error) {
	dep := dependency.FromContext(ctx)
	db := dep.DBClient()
	if db == nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Database client unavailable", nil)
	}

	normDialect := normalizeDialectName(db.Dialect())
	schemaVersion := ""
	if s, err := db.Setting.Query().Where(entsetting.Name(inventory.SchemaRevisionSettingName)).Only(ctx); err == nil {
		schemaVersion = s.Value
	}
	schemaUpToDate := schemaVersion == inventory.CurrentSchemaRevision

	dbVersion, integrityMsg, integrityOK := probeDatabaseHealth(ctx, db, normDialect)

	tables := make([]SnapshotTableStat, 0, 14)
	addEntCount := func(name string, fn func() (int, error)) {
		cnt, err := fn()
		if err != nil {
			tables = append(tables, SnapshotTableStat{Table: name, Count: -1, Available: false})
			return
		}
		tables = append(tables, SnapshotTableStat{Table: name, Count: int64(cnt), Available: true})
	}
	addSQLCount := func(name string) {
		cnt, ok := queryTableCount(ctx, db, name)
		tables = append(tables, SnapshotTableStat{Table: name, Count: cnt, Available: ok})
	}

	addEntCount("users", func() (int, error) { return db.User.Query().Count(ctx) })
	addEntCount("groups", func() (int, error) { return db.Group.Query().Count(ctx) })
	addEntCount("files", func() (int, error) { return db.File.Query().Count(ctx) })
	addEntCount("entities", func() (int, error) { return db.Entity.Query().Count(ctx) })
	addEntCount("shares", func() (int, error) { return db.Share.Query().Count(ctx) })
	addEntCount("storage_policies", func() (int, error) { return db.StoragePolicy.Query().Count(ctx) })
	addEntCount("smart_views", func() (int, error) { return db.SmartView.Query().Count(ctx) })
	addEntCount("webhooks", func() (int, error) { return db.Webhook.Query().Count(ctx) })
	addEntCount("audit_logs", func() (int, error) { return db.AuditLog.Query().Count(ctx) })
	addSQLCount("folder_filing_rules")
	addSQLCount("lifecycle_policies")
	addSQLCount("lifecycle_runs")
	addSQLCount("reading_progress")
	addSQLCount("reading_annotations")

	policyStats, totalBytes := summarizeStoragePolicies(ctx, db)

	status := "ok"
	if !integrityOK || !schemaUpToDate {
		status = "degraded"
	}

	return &SnapshotHealthResponse{
		Status:                status,
		Dialect:               normDialect,
		DBVersion:             dbVersion,
		SchemaVersion:         schemaVersion,
		ExpectedSchemaVersion: inventory.CurrentSchemaRevision,
		SchemaUpToDate:        schemaUpToDate,
		IntegrityCheck:        integrityMsg,
		IntegrityOK:           integrityOK,
		GoVersion:             runtime.Version(),
		AppVersion:            constants.BackendVersion,
		CheckedAt:             time.Now().UTC().Format(time.RFC3339),
		TotalTrackedBytes:     totalBytes,
		Tables:                tables,
		StoragePolicies:       policyStats,
	}, nil
}

func probeDatabaseHealth(ctx context.Context, db *ent.Client, normDialect string) (version string, integrity string, ok bool) {
	switch normDialect {
	case "sqlite":
		if rows, err := db.QueryContext(ctx, `SELECT sqlite_version()`); err == nil {
			if rows.Next() {
				_ = rows.Scan(&version)
			}
			_ = rows.Close()
		}
		rows, err := db.QueryContext(ctx, `PRAGMA integrity_check`)
		if err != nil {
			return version, err.Error(), false
		}
		defer rows.Close()
		results := make([]string, 0, 2)
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err == nil {
				results = append(results, line)
			}
		}
		if err := rows.Err(); err != nil {
			return version, err.Error(), false
		}
		joined := strings.Join(results, "; ")
		return version, joined, len(results) == 1 && strings.EqualFold(strings.TrimSpace(results[0]), "ok")

	case "mysql":
		rows, err := db.QueryContext(ctx, `SELECT VERSION()`)
		if err != nil {
			return "", err.Error(), false
		}
		defer rows.Close()
		if rows.Next() {
			if err := rows.Scan(&version); err != nil {
				return "", err.Error(), false
			}
		}
		return version, "connected", true

	case "postgres":
		rows, err := db.QueryContext(ctx, `SELECT version()`)
		if err != nil {
			return "", err.Error(), false
		}
		defer rows.Close()
		if rows.Next() {
			if err := rows.Scan(&version); err != nil {
				return "", err.Error(), false
			}
		}
		return version, "connected", true

	default:
		return "", "unknown dialect", false
	}
}

func queryTableCount(ctx context.Context, db *ent.Client, tableName string) (int64, bool) {
	// tableName is strictly sourced from hardcoded literals in GetAdminSnapshotHealth.
	rows, err := db.QueryContext(ctx, "SELECT COUNT(*) FROM "+tableName)
	if err != nil {
		return -1, false
	}
	defer rows.Close()
	if !rows.Next() {
		return -1, false
	}
	var cnt int64
	if err := rows.Scan(&cnt); err != nil {
		return -1, false
	}
	return cnt, true
}

func summarizeStoragePolicies(ctx context.Context, db *ent.Client) ([]SnapshotStoragePolicyStat, int64) {
	policyRows, err := db.StoragePolicy.Query().Order(ent.Asc(storagepolicy.FieldID)).All(ctx)
	if err != nil {
		return []SnapshotStoragePolicyStat{}, 0
	}
	statsMap := make(map[int]*SnapshotStoragePolicyStat, len(policyRows))
	out := make([]SnapshotStoragePolicyStat, 0, len(policyRows))
	for _, p := range policyRows {
		stat := SnapshotStoragePolicyStat{
			ID:      p.ID,
			Name:    p.Name,
			Type:    p.Type,
			MaxSize: p.MaxSize,
		}
		out = append(out, stat)
	}
	for i := range out {
		statsMap[out[i].ID] = &out[i]
	}

	var totalBytes int64
	rows, err := db.QueryContext(ctx, `SELECT storage_policy_entities, COUNT(*), COALESCE(SUM(size), 0) FROM entities GROUP BY storage_policy_entities`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var policyID int
			var cnt int64
			var sumBytes int64
			if err := rows.Scan(&policyID, &cnt, &sumBytes); err != nil {
				continue
			}
			totalBytes += sumBytes
			if s, exists := statsMap[policyID]; exists {
				s.EntityCount = cnt
				s.TotalBytes = sumBytes
			}
		}
	}
	return out, totalBytes
}
