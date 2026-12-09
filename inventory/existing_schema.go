package inventory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/setting"
)

// ValidateExistingDBSchema is the read-only startup gate for adopting a
// previously initialized site. Markers and identity keys are a compatibility
// check, not a substitute for a schema/backup restore and upgrade rehearsal.
func ValidateExistingDBSchema(ctx context.Context, client *ent.Client, requiredDbVersion string) error {
	const maximumRows = 128
	identity := []string{"hash_id_salt", "secret_key", "siteID"}
	required, requiredPro, err := installedVersion(requiredDbVersion)
	if err != nil {
		return errors.New("invalid required database version")
	}
	rows, err := client.Setting.Query().
		Where(setting.Or(setting.NameHasPrefix(DBVersionPrefix), setting.NameIn(identity...))).
		Limit(maximumRows+1).
		Select(setting.FieldName, setting.FieldValue).All(ctx)
	if err != nil {
		return fmt.Errorf("could not read installed database markers: %w", err)
	}
	if len(rows) > maximumRows {
		return errors.New("too many database version or identity records")
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		if _, exists := values[row.Name]; exists {
			return errors.New("duplicate database version or identity record")
		}
		values[row.Name] = row.Value
		if strings.HasPrefix(row.Name, DBVersionPrefix) {
			version, pro, err := installedVersion(strings.TrimPrefix(row.Name, DBVersionPrefix))
			if err != nil || row.Value != "installed" {
				return errors.New("invalid installed database version marker")
			}
			if pro != requiredPro || version.GreaterThan(required) {
				return errors.New("database has a newer or incompatible edition marker")
			}
		}
	}
	if values[DBVersionPrefix+requiredDbVersion] != "installed" {
		return errors.New("required database schema version is not installed")
	}
	for _, key := range identity {
		if strings.TrimSpace(values[key]) == "" {
			return fmt.Errorf("existing database identity setting %s is missing", key)
		}
		// Environment overrides take priority over the database and the
		// legacy settings loader logs their values. In adoption mode use the
		// persisted identity only, even if an override happens to match.
		if _, ok := os.LookupEnv("CR_SETTING_" + key); ok {
			return fmt.Errorf("runtime override is not allowed for database identity setting %s", key)
		}
	}
	return nil
}

func installedVersion(value string) (*semver.Version, bool, error) {
	pro := strings.HasSuffix(value, "-pro")
	version, err := semver.StrictNewVersion(strings.TrimSuffix(value, "-pro"))
	return version, pro, err
}
