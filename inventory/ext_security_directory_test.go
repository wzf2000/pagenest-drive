package inventory

import (
	"context"
	"testing"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/user"
)

func TestEXTActiveUserDirectoryAndProfile(t *testing.T) {
	f := newStorageQuotaFixture(t, 1000)
	ctx := context.WithValue(context.Background(), LoadUserGroup{}, true)
	users := NewUserClient(f.client)
	for _, status := range []user.Status{user.StatusActive, user.StatusInactive, user.StatusManualBanned, user.StatusSysBanned} {
		u, err := f.client.User.Create().
			SetEmail("ext-directory-" + string(status) + "@example.test").
			SetNick("ext-directory-nick-" + string(status)).
			SetStatus(status).SetGroupID(f.group.ID).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		adminRow, err := users.GetByID(ctx, u.ID)
		if err != nil || adminRow.ID != u.ID || adminRow.Status != status {
			t.Fatalf("administrative lookup changed for %s: %v", status, err)
		}
		activeRow, err := users.GetActiveByID(ctx, u.ID)
		if status == user.StatusActive {
			if err != nil || activeRow.ID != u.ID || activeRow.Edges.Group == nil || activeRow.Edges.Group.ID != f.group.ID {
				t.Fatalf("active profile or group edge missing: %v", err)
			}
		} else if !ent.IsNotFound(err) || activeRow != nil {
			t.Fatalf("non-active user %s exposed by profile lookup: %v", status, err)
		}
	}
	for _, keyword := range []string{"@example.test", "ext-directory-nick-"} {
		rows, err := users.SearchActive(ctx, 10, keyword)
		if err != nil {
			t.Fatal(err)
		}
		// The quota fixture also has an active user matching the email suffix.
		want := 1
		if keyword == "@example.test" {
			want = 2
		}
		if len(rows) != want {
			t.Fatalf("directory returned %d rows, want %d", len(rows), want)
		}
		for _, row := range rows {
			if row.Status != user.StatusActive {
				t.Fatalf("directory exposed a non-active %s record", row.Status)
			}
		}
	}
}
