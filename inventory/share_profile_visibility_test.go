package inventory

import (
	"context"
	"slices"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent/share"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
)

func TestPublicProfileSharePagination(t *testing.T) {
	f := newEXTAccessFixture(t)
	ctx := context.Background()
	create := func(props *types.ShareProps, password string) int {
		t.Helper()
		row, err := f.shares.Upsert(ctx, &CreateShareParams{
			OwnerID: f.owner.ID, FileID: f.source.ID, Props: props, Password: password,
		})
		if err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	restricted := &types.ShareProps{EXTAccess: &types.EXTShareAccess{
		Enabled: true, UserIDs: []int{f.recipient.ID},
	}}
	disabled := &types.ShareProps{EXTAccess: &types.EXTShareAccess{}}
	public := []int{create(nil, ""), create(disabled, "")}
	restrictedIDs := make([]int, 0, 8)
	for i := 0; i < 8; i++ {
		restrictedIDs = append(restrictedIDs, create(restricted, ""))
	}
	withPassword := create(nil, "synthetic-password")
	public = append(public, create(&types.ShareProps{ShareView: true}, ""), create(nil, ""), create(disabled, ""))

	cursor := func(t *testing.T, order OrderDirection, hideRestricted bool, expected []int) {
		t.Helper()
		token := ""
		for start := 0; start < len(expected); start += 2 {
			end := min(start+2, len(expected))
			result, err := f.shares.List(ctx, &ListShareArgs{
				PaginationArgs: &PaginationArgs{UseCursorPagination: true, PageSize: 2, Order: order, PageToken: token},
				UserID: f.owner.ID, PublicOnly: true, HideRestricted: hideRestricted,
			})
			if err != nil {
				t.Fatal(err)
			}
			got := make([]int, 0, len(result.Shares))
			for _, item := range result.Shares {
				got = append(got, item.ID)
			}
			if !result.IsCursor || !slices.Equal(got, expected[start:end]) {
				t.Fatalf("page %d: got %v want %v", start/2, got, expected[start:end])
			}
			token = result.NextPageToken
			if end == len(expected) {
				if token != "" {
					t.Fatal("invisible tail created a next page")
				}
				break
			}
			decoded, err := pageTokenFromString(token, f.hasher, hashid.ShareID)
			if err != nil || decoded.ID != got[len(got)-1] {
				t.Fatalf("cursor did not name the last returned row: %v", err)
			}
		}
	}

	t.Run("non-owner ascending", func(t *testing.T) {
		cursor(t, OrderDirectionAsc, true, public)
	})
	t.Run("non-owner descending", func(t *testing.T) {
		reverse := slices.Clone(public)
		slices.Reverse(reverse)
		cursor(t, OrderDirectionDesc, true, reverse)
	})
	t.Run("owner retains restricted shares on profile and password filtering", func(t *testing.T) {
		allProfile := slices.Concat(public[:2], restrictedIDs, public[2:])
		cursor(t, OrderDirectionAsc, false, allProfile)
		result, err := f.shares.List(ctx, &ListShareArgs{
			PaginationArgs: &PaginationArgs{PageSize: 30}, UserID: f.owner.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range result.Shares {
			found = found || item.ID == withPassword
		}
		if !found || result.TotalItems != len(allProfile)+1 {
			t.Fatal("owner management listing changed")
		}
	})
	t.Run("offset count and pagination have the same visibility", func(t *testing.T) {
		result, err := f.shares.List(ctx, &ListShareArgs{
			PaginationArgs: &PaginationArgs{PageSize: 2, Page: 1, Order: OrderDirectionAsc},
			UserID: f.owner.ID, PublicOnly: true, HideRestricted: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if result.TotalItems != len(public) || len(result.Shares) != 2 ||
			result.Shares[0].ID != public[2] || result.Shares[1].ID != public[3] {
			t.Fatal("offset or total considered an invisible row")
		}
	})
	t.Run("hidden-only result has no cursor", func(t *testing.T) {
		result, err := f.shares.List(ctx, &ListShareArgs{
			PaginationArgs: &PaginationArgs{UseCursorPagination: true, PageSize: 2},
			UserID: f.owner.ID, PublicOnly: true, HideRestricted: true, ShareIDs: restrictedIDs,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Shares) != 0 || result.NextPageToken != "" {
			t.Fatal("restricted-only rows became discoverable")
		}
	})
}

func TestPublicProfileShareSQLiteRequiresStrictJSONBoolean(t *testing.T) {
	f := newStorageQuotaFixture(t, 1)
	// Exercise the actual generated predicate against raw JSON. Invalid typed
	// rows never get decoded or served here; this rejects coercion by SQL.
	table := sql.Table("fixture").As("f")
	query := sql.Dialect(dialect.SQLite).Select(table.C("props")).From(table)
	withoutRestrictedProfileShares(query)
	statement, args := query.Query()
	if len(args) != 0 || query.Err() != nil {
		t.Fatal("unexpected predicate construction")
	}
	for _, row := range []struct {
		name string
		json any
		visible bool
	}{
		{"SQL null", nil, true},
		{"legacy", `{"show_read_me":true}`, true},
		{"JSON null", `{"ext_access":null}`, true},
		{"missing enabled", `{"ext_access":{}}`, true},
		{"explicit null", `{"ext_access":{"enabled":null}}`, true},
		{"disabled", `{"ext_access":{"enabled":false}}`, true},
		{"enabled", `{"ext_access":{"enabled":true}}`, false},
		{"string true", `{"ext_access":{"enabled":"true"}}`, true},
		{"numeric one", `{"ext_access":{"enabled":1}}`, true},
		{"array with true", `{"ext_access":{"enabled":[true]}}`, true},
		{"malformed SQL JSON text", `{"ext_access":}`, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			var count int
			err := f.driver.DB().QueryRowContext(context.Background(),
				"WITH fixture(props) AS (VALUES (?)) SELECT COUNT(*) FROM ("+statement+")", row.json).Scan(&count)
			if row.name == "malformed SQL JSON text" {
				if err == nil {
					t.Fatal("malformed SQL JSON did not fail closed")
				}
				return
			}
			if err != nil || (count == 1) != row.visible {
				t.Fatalf("count=%d; err=%v; want visible %t", count, err, row.visible)
			}
		})
	}
}

func TestPublicProfileShareDialectSQL(t *testing.T) {
	for _, row := range []struct {
		name string
		terms []string
	}{
		{dialect.MySQL, []string{"COALESCE(", "JSON_TYPE(JSON_EXTRACT(`s`.`props`, '$.ext_access.enabled')) = 'BOOLEAN'", "JSON_UNQUOTE(JSON_EXTRACT(`s`.`props`, '$.ext_access.enabled')) = 'true'", ", 0) = 0"}},
		{dialect.Postgres, []string{`("s"."props" -> 'ext_access' -> 'enabled')::jsonb IS DISTINCT FROM 'true'::jsonb`}},
		{"unknown", []string{"WHERE 1 = 0"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			table := sql.Table(share.Table).As("s")
			query := sql.Dialect(row.name).Select(table.C(share.FieldID)).From(table)
			withoutRestrictedProfileShares(query)
			raw, args := query.Query()
			if len(args) != 0 || query.Err() != nil {
				t.Fatalf("invalid query %s: %v", raw, query.Err())
			}
			for _, term := range row.terms {
				if !strings.Contains(raw, term) {
					t.Fatalf("query %s does not contain %s", raw, term)
				}
			}
		})
	}
}
