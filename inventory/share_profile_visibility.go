package inventory

import (
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent/share"
)

// withoutRestrictedProfileShares excludes only the JSON boolean true written
// by the typed share properties. SQL NULL, absent fields, JSON null and false
// preserve the upstream public listing. Do not use a truthy numeric cast or
// let strings such as "true" be silently accepted as enabled.
func withoutRestrictedProfileShares(s *sql.Selector) {
	s.Where(sql.P(func(b *sql.Builder) {
		column := s.C(share.FieldProps)
		const path = "'$.ext_access.enabled'"
		switch b.Dialect() {
		case dialect.SQLite:
			b.WriteString("COALESCE(JSON_TYPE(").Ident(column).WriteString(", " + path + ") = 'true', 0) = 0")
		case dialect.MySQL: // MariaDB uses the same ent dialect and function forms.
			b.WriteString("COALESCE(JSON_TYPE(JSON_EXTRACT(").Ident(column).
				WriteString(", " + path + ")) = 'BOOLEAN' AND JSON_UNQUOTE(JSON_EXTRACT(").
				Ident(column).WriteString(", " + path + ")) = 'true', 0) = 0")
		case dialect.Postgres:
			b.WriteString("(").Ident(column).
				WriteString(" -> 'ext_access' -> 'enabled')::jsonb IS DISTINCT FROM 'true'::jsonb")
		default:
			// Unknown/unsupported dialects must not paginate unfiltered data.
			b.WriteString("1 = 0")
		}
	}))
}
