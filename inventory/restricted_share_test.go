package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
)

type extAccessFixture struct {
	*storageQuotaFixture
	shares    ShareClient
	source    *ent.File
	recipient *ent.User
	other     *ent.User
}

func newEXTAccessFixture(t *testing.T) *extAccessFixture {
	t.Helper()
	f := newStorageQuotaFixture(t, 1000)
	f.owner.Edges.Group = f.group
	source, err := f.client.File.Create().SetName("restricted-folder").SetType(int(types.FileTypeFolder)).
		SetOwner(f.owner).SetParent(f.root).Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	newUser := func(name string) *ent.User {
		t.Helper()
		u, err := f.client.User.Create().SetEmail(name + "@example.test").SetNick(name).
			SetGroup(f.group).SetStatus(user.StatusActive).Save(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		u.Edges.Group = f.group
		return u
	}
	return &extAccessFixture{storageQuotaFixture: f,
		shares: NewShareClient(f.client, conf.SQLiteDB, f.hasher), source: source,
		recipient: newUser("named-recipient"), other: newUser("unrelated-recipient")}
}

func (f *extAccessFixture) create(t *testing.T, access *types.EXTShareAccess) *ent.Share {
	t.Helper()
	s, err := f.shares.Upsert(context.Background(), &CreateShareParams{
		OwnerID: f.owner.ID, FileID: f.source.ID,
		Props: &types.ShareProps{ShareView: true, EXTAccess: access},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *extAccessFixture) reload(t *testing.T, id int) *ent.Share {
	t.Helper()
	ctx := context.WithValue(context.Background(), LoadShareUser{}, true)
	ctx = context.WithValue(ctx, LoadShareFile{}, true)
	s, err := f.shares.GetByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestEXTRestrictedShareLegacyPropsRemainOptional(t *testing.T) {
	legacy, err := json.Marshal(&types.ShareProps{ShareView: true})
	if err != nil || strings.Contains(string(legacy), "ext_access") {
		t.Fatal("legacy share props unexpectedly acquired an access restriction", err)
	}
	props := &types.ShareProps{EXTAccess: &types.EXTShareAccess{Enabled: true, UserIDs: []int{2, 3}}}
	encoded, err := json.Marshal(props)
	if err != nil {
		t.Fatal(err)
	}
	var decoded types.ShareProps
	if err := json.Unmarshal(encoded, &decoded); err != nil || !reflect.DeepEqual(decoded.EXTAccess, props.EXTAccess) {
		t.Fatal("typed restriction did not round trip through database JSON", err)
	}
}

func TestEXTRestrictedShareCreationIncludesAccessInFirstInsert(t *testing.T) {
	f := newEXTAccessFixture(t)
	seen := false
	f.client.Share.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, mutation ent.Mutation) (ent.Value, error) {
			if mutation.Op() == ent.OpCreate {
				m, ok := mutation.(*ent.ShareMutation)
				if !ok {
					return nil, errors.New("unexpected share mutation type")
				}
				props, ok := m.Props()
				if !ok || props == nil || props.EXTAccess == nil || !props.EXTAccess.Enabled ||
					!reflect.DeepEqual(props.EXTAccess.UserIDs, []int{f.recipient.ID}) {
					return nil, errors.New("first share insert was not already restricted")
				}
				seen = true
			}
			return next.Mutate(ctx, mutation)
		})
	})
	created := f.create(t, &types.EXTShareAccess{Enabled: true, UserIDs: []int{f.recipient.ID}})
	if !seen || created.ID <= 0 {
		t.Fatal("restricted share did not pass the first-insert authorization assertion")
	}
	stored := f.reload(t, created.ID)
	if stored.Props == nil || stored.Props.EXTAccess == nil || !stored.Props.EXTAccess.Enabled ||
		!reflect.DeepEqual(stored.Props.EXTAccess.UserIDs, []int{f.recipient.ID}) {
		t.Fatal("committed share lost its restriction")
	}
	if _, err := created.QueryUser().Only(context.Background()); err != nil {
		t.Fatal("committed share was returned with a finished transaction client", err)
	}
	if f.used(t) != 0 || f.driver.DB().Stats().InUse != 0 {
		t.Fatal("share creation charged storage or retained a database connection")
	}
}

func TestEXTRestrictedShareInvalidRecipientsLeaveNoPublicRow(t *testing.T) {
	f := newEXTAccessFixture(t)
	ctx := context.Background()
	inactive, err := f.client.User.Create().SetEmail("inactive-access@example.test").SetNick("inactive").
		SetGroup(f.group).SetStatus(user.StatusManualBanned).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := f.client.User.Create().SetEmail("deleted-access@example.test").SetNick("deleted").
		SetGroup(f.group).SetDeletedAt(time.Now()).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tooMany := make([]int, 33)
	for i := range tooMany {
		tooMany[i] = i + 1
	}
	for name, ids := range map[string][]int{
		"owner": {f.owner.ID}, "zero": {0}, "negative": {-1},
		"duplicate": {f.recipient.ID, f.recipient.ID}, "missing": {1000000000},
		"inactive": {inactive.ID}, "deleted": {deleted.ID}, "over-limit": tooMany,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := f.shares.Upsert(ctx, &CreateShareParams{OwnerID: f.owner.ID, FileID: f.source.ID,
				Props: &types.ShareProps{EXTAccess: &types.EXTShareAccess{Enabled: true, UserIDs: ids}}})
			if err == nil {
				t.Fatal("invalid recipient configuration was accepted")
			}
			if count, err := f.client.Share.Query().Count(ctx); err != nil || count != 0 {
				t.Fatal("rejected restricted-share creation left a public or partial share row", count, err)
			}
			if f.driver.DB().Stats().InUse != 0 {
				t.Fatal("invalid configuration leaked the fixture's single database connection")
			}
		})
	}
}

func TestEXTRestrictedShareLegacyUpdatePreservesLatestRestriction(t *testing.T) {
	f := newEXTAccessFixture(t)
	ctx := context.Background()
	created := f.create(t, &types.EXTShareAccess{Enabled: true, UserIDs: []int{f.recipient.ID}})
	// These deliberately omit OwnerID/FileID, as existing inventory clients do.
	if _, err := f.shares.Upsert(ctx, &CreateShareParams{Existed: created,
		Props: &types.ShareProps{ShowReadMe: true}}); err != nil {
		t.Fatal(err)
	}
	stored := f.reload(t, created.ID)
	if stored.Props.EXTAccess == nil || !stored.Props.EXTAccess.Enabled ||
		!reflect.DeepEqual(stored.Props.EXTAccess.UserIDs, []int{f.recipient.ID}) || !stored.Props.ShowReadMe {
		t.Fatal("legacy props update silently made a restricted share public")
	}
	if _, err := f.shares.Upsert(ctx, &CreateShareParams{Existed: stored,
		Props: &types.ShareProps{EXTAccess: &types.EXTShareAccess{Enabled: true, UserIDs: []int{f.other.ID}}}}); err != nil {
		t.Fatal(err)
	}
	// The old caller still holds the original model. It must merge from the
	// current database restriction, not reintroduce a stale recipient list.
	if _, err := f.shares.Upsert(ctx, &CreateShareParams{Existed: created,
		Props: &types.ShareProps{ShareView: true}}); err != nil {
		t.Fatal(err)
	}
	stored = f.reload(t, created.ID)
	if stored.Props.EXTAccess == nil || !stored.Props.EXTAccess.Enabled ||
		!reflect.DeepEqual(stored.Props.EXTAccess.UserIDs, []int{f.other.ID}) {
		t.Fatal("stale legacy caller restored revoked recipients or opened the share")
	}
	if _, err := f.shares.Upsert(ctx, &CreateShareParams{Existed: created, RemainDownloads: 5}); err != nil {
		t.Fatal(err)
	}
	stored = f.reload(t, created.ID)
	if stored.Props.EXTAccess == nil || !reflect.DeepEqual(stored.Props.EXTAccess.UserIDs, []int{f.other.ID}) {
		t.Fatal("update with absent props discarded the restriction")
	}
	if _, err := f.shares.Upsert(ctx, &CreateShareParams{Existed: stored,
		Props: &types.ShareProps{EXTAccess: &types.EXTShareAccess{Enabled: false, UserIDs: []int{f.recipient.ID}}}}); err != nil {
		t.Fatal(err)
	}
	stored = f.reload(t, created.ID)
	if stored.Props.EXTAccess != nil && (stored.Props.EXTAccess.Enabled || len(stored.Props.EXTAccess.UserIDs) != 0) {
		t.Fatal("explicit public conversion retained active restrictions or recipient identities")
	}
	if err := CheckEXTShareAccess(ctx, f.client, stored, nil); err != nil {
		t.Fatal("explicitly public share no longer permits its legacy anonymous path", err)
	}
}

func TestEXTRestrictedShareInvalidEditRollsBackWithoutOpeningExistingShare(t *testing.T) {
	f := newEXTAccessFixture(t)
	ctx := context.Background()
	created := f.create(t, &types.EXTShareAccess{Enabled: true, UserIDs: []int{f.recipient.ID}})
	before := f.reload(t, created.ID)
	if _, err := f.shares.Upsert(ctx, &CreateShareParams{Existed: created, RemainDownloads: 100,
		Props: &types.ShareProps{ShowReadMe: true, EXTAccess: &types.EXTShareAccess{
			Enabled: true, UserIDs: []int{f.recipient.ID, f.recipient.ID},
		}}}); err == nil {
		t.Fatal("invalid recipient edit was accepted")
	}
	after := f.reload(t, created.ID)
	if !reflect.DeepEqual(after.Props, before.Props) || !reflect.DeepEqual(after.RemainDownloads, before.RemainDownloads) ||
		after.Views != before.Views || after.Downloads != before.Downloads || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("failed recipient edit partially changed the existing share")
	}
	if err := CheckEXTShareAccess(ctx, f.client, after, f.recipient); err != nil {
		t.Fatal("failed edit removed the previously authorized recipient", err)
	}
	if err := CheckEXTShareAccess(ctx, f.client, after, f.other); err == nil {
		t.Fatal("failed edit made the old restricted share accessible to a non-recipient")
	}
	if f.driver.DB().Stats().InUse != 0 || f.used(t) != 0 {
		t.Fatal("failed recipient edit retained a database connection or changed owner quota")
	}
}

func TestEXTRestrictedShareFreshRecipientsAndNoAdministratorBypass(t *testing.T) {
	f := newEXTAccessFixture(t)
	ctx := context.Background()
	permissions := &boolset.BooleanSet{}
	boolset.Set(types.GroupPermissionIsAdmin, true, permissions)
	adminGroup, err := f.client.Group.Create().SetName("access-admin").SetMaxStorage(1000).
		SetPermissions(permissions).SetStoragePolicyID(f.policy.ID).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := f.client.User.Create().SetEmail("access-admin@example.test").SetNick("admin").
		SetGroup(adminGroup).SetStatus(user.StatusActive).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	admin.Edges.Group = adminGroup
	stored := f.reload(t, f.create(t, &types.EXTShareAccess{Enabled: true, UserIDs: []int{f.recipient.ID}}).ID)
	for _, actor := range []*ent.User{nil, {ID: 0}, f.other, admin} {
		if err := CheckEXTShareAccess(ctx, f.client, stored, actor); err == nil {
			t.Fatal("unlisted/anonymous actor bypassed the named-user restriction")
		}
	}
	for _, actor := range []*ent.User{f.owner, f.recipient} {
		if err := CheckEXTShareAccess(ctx, f.client, stored, actor); err != nil {
			t.Fatal("active owner or named recipient was rejected", err)
		}
	}
	if err := f.client.User.UpdateOneID(f.recipient.ID).SetStatus(user.StatusInactive).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := CheckEXTShareAccess(ctx, f.client, stored, f.recipient); err == nil {
		t.Fatal("stale active user model bypassed a database account deactivation")
	}
	if err := f.client.User.UpdateOneID(f.recipient.ID).SetStatus(user.StatusActive).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := CheckEXTShareAccess(ctx, f.client, stored, f.recipient); err != nil {
		t.Fatal("reactivated named recipient was not recognized", err)
	}
	if err := f.client.User.UpdateOneID(f.recipient.ID).SetDeletedAt(time.Now()).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := CheckEXTShareAccess(ctx, f.client, stored, f.recipient); err == nil {
		t.Fatal("soft-deleted named user retained access through its cached model")
	}
}

func TestEXTRestrictedShareDenyAllAndMaximumRecipientBoundary(t *testing.T) {
	f := newEXTAccessFixture(t)
	ctx := context.Background()
	denyAll := f.reload(t, f.create(t, &types.EXTShareAccess{Enabled: true, UserIDs: []int{}}).ID)
	if err := CheckEXTShareAccess(ctx, f.client, denyAll, f.owner); err != nil {
		t.Fatal("empty recipient list also denied its owner", err)
	}
	for _, actor := range []*ent.User{nil, f.recipient, f.other} {
		if err := CheckEXTShareAccess(ctx, f.client, denyAll, actor); err == nil {
			t.Fatal("empty enabled recipient list was interpreted as public")
		}
	}
	ids := []int{f.recipient.ID, f.other.ID}
	for i := len(ids); i < 32; i++ {
		u, err := f.client.User.Create().SetEmail(fmt.Sprintf("access-boundary-%d@example.test", i)).
			SetNick(fmt.Sprintf("boundary-%d", i)).SetGroup(f.group).SetStatus(user.StatusActive).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.ID)
	}
	maximum := f.reload(t, f.create(t, &types.EXTShareAccess{Enabled: true, UserIDs: ids}).ID)
	if maximum.Props.EXTAccess == nil || len(maximum.Props.EXTAccess.UserIDs) != 32 {
		t.Fatal("valid 32-recipient boundary did not persist")
	}
}
