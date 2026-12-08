package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

func TestEXTWeightedPolicyConfigurationBoundaries(t *testing.T) {
	for name, assignments := range map[string][]types.EXTStoragePolicyAssignment{
		"negative-id":       {{PolicyID: -1, Weight: 1}},
		"zero-id":           {{PolicyID: 0, Weight: 1}},
		"duplicate":         {{PolicyID: 1, Weight: 1}, {PolicyID: 1, Weight: 0}},
		"negative-weight":   {{PolicyID: 1, Weight: -1}},
		"weight-over-limit": {{PolicyID: 1, Weight: EXTMaxStoragePolicyWeight + 1}},
		"all-disabled":      {{PolicyID: 1, Weight: 0}, {PolicyID: 2, Weight: 0}},
	} {
		t.Run(name, func(t *testing.T) {
			if ValidateEXTStoragePolicyAssignments(assignments) == nil {
				t.Fatal("invalid configuration was accepted")
			}
		})
	}
	max := make([]types.EXTStoragePolicyAssignment, EXTMaxStoragePolicies)
	for i := range max {
		max[i] = types.EXTStoragePolicyAssignment{PolicyID: i + 1, Weight: EXTMaxStoragePolicyWeight}
	}
	if err := ValidateEXTStoragePolicyAssignments(max); err != nil {
		t.Fatal("valid bounded total was rejected", err)
	}
	if ValidateEXTStoragePolicyAssignments(append(max, types.EXTStoragePolicyAssignment{PolicyID: 33, Weight: 1})) == nil {
		t.Fatal("more than 32 policies were accepted")
	}
	for _, valid := range [][]types.EXTStoragePolicyAssignment{nil, {}, {{PolicyID: 1, Weight: 0}, {PolicyID: 2, Weight: 1}}} {
		if err := ValidateEXTStoragePolicyAssignments(valid); err != nil {
			t.Fatal(err)
		}
	}
	legacy, err := json.Marshal(&types.GroupSetting{TrashRetention: 7})
	if err != nil || strings.Contains(string(legacy), "ext_storage_policies") {
		t.Fatal("empty configuration changed legacy JSON", string(legacy), err)
	}
}

func TestEXTWeightedPolicySelectionUsesExactWeightIntervals(t *testing.T) {
	a, b := &ent.StoragePolicy{ID: 1}, &ent.StoragePolicy{ID: 2}
	pool := []EXTWeightedStoragePolicy{{Policy: a, Weight: 1}, {Policy: b, Weight: 3}}
	counts := map[int]int{}
	for draw := int64(0); draw < 4; draw++ {
		policy, err := selectEXTStoragePolicyAt(pool, draw)
		if err != nil {
			t.Fatal(err)
		}
		counts[policy.ID]++
	}
	if counts[1] != 1 || counts[2] != 3 {
		t.Fatal("weight intervals changed", counts)
	}
	for _, draw := range []int64{-1, 4} {
		if _, err := selectEXTStoragePolicyAt(pool, draw); err == nil {
			t.Fatal("out-of-range selection was accepted")
		}
	}
	if _, err := SelectEXTStoragePolicy([]EXTWeightedStoragePolicy{{Policy: a, Weight: 1}}); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]EXTWeightedStoragePolicy{nil, {{Policy: a, Weight: 0}}, {{Policy: nil, Weight: 1}}} {
		if _, err := SelectEXTStoragePolicy(invalid); err == nil {
			t.Fatal("invalid selection pool accepted")
		}
	}
}

func TestEXTWeightedPolicySQLiteConfigurationAndDeletionReferences(t *testing.T) {
	f := newStorageQuotaFixture(t, 1000)
	ctx := context.Background()
	second, err := f.client.StoragePolicy.Create().SetName("weighted-second").SetType("local").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assignments := []types.EXTStoragePolicyAssignment{{PolicyID: f.policy.ID, Weight: 1}, {PolicyID: second.ID, Weight: 0}}
	g := *f.group
	g.Settings = &types.GroupSetting{EXTStoragePolicies: assignments, TrashRetention: 7}
	g.Edges.StoragePolicies = f.policy
	gc := NewGroupClient(f.client, conf.SQLiteDB, nil)
	persisted, err := gc.Upsert(ctx, &g)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := persisted.QueryStoragePolicies().Only(ctx); err != nil {
		t.Fatal("committed group retained a finished transaction client", err)
	}
	loaded, err := gc.GetByID(ctx, g.ID)
	if err != nil || !reflect.DeepEqual(loaded.Settings.EXTStoragePolicies, assignments) || loaded.Settings.TrashRetention != 7 {
		t.Fatal("configuration did not round-trip unchanged", loaded, err)
	}
	pc := NewStoragePolicyClient(f.client, cache.NewMemoStore("", logging.NewConsoleLogger(logging.LevelError)))
	if err := pc.Delete(ctx, second); err == nil {
		t.Fatal("a disabled-but-configured policy was deleted")
	} else {
		var app serializer.AppError
		if !errors.As(err, &app) || app.ErrCode() != serializer.CodePolicyUsedByGroups {
			t.Fatal("incorrect reference denial", err)
		}
	}
	g.Settings.EXTStoragePolicies = []types.EXTStoragePolicyAssignment{{PolicyID: f.policy.ID, Weight: 1}}
	if _, err := gc.Upsert(ctx, &g); err != nil {
		t.Fatal(err)
	}
	if err := pc.Delete(ctx, second); err != nil {
		t.Fatal("unreferenced empty policy could not be removed", err)
	}
	for name, id := range map[string]int{"missing": second.ID + 500, "removed": second.ID} {
		t.Run(name, func(t *testing.T) {
			g.Settings.EXTStoragePolicies = []types.EXTStoragePolicyAssignment{{PolicyID: id, Weight: 1}}
			if _, err := gc.Upsert(ctx, &g); err == nil {
				t.Fatal("missing policy reference persisted")
			}
		})
	}
}

func TestEXTWeightedPolicyConfigurationAndDeletionAreDatabaseSerialized(t *testing.T) {
	f := newStorageQuotaFixture(t, 1000)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target, err := f.client.StoragePolicy.Create().SetName("weighted-race-target").SetType("local").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ready, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	defer finish()
	f.client.Group.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, mutation ent.Mutation) (ent.Value, error) {
			if mutation.Op().Is(ent.OpCreate) {
				close(ready)
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return next.Mutate(ctx, mutation)
		})
	})
	configured := make(chan error, 1)
	gc := NewGroupClient(f.client, conf.SQLiteDB, nil)
	go func() {
		_, err := gc.Upsert(ctx, &ent.Group{
			Name: "weighted-race-group", MaxStorage: 1000, Permissions: f.group.Permissions,
			Settings: &types.GroupSetting{EXTStoragePolicies: []types.EXTStoragePolicyAssignment{{PolicyID: target.ID, Weight: 1}}},
			Edges:    ent.GroupEdges{StoragePolicies: f.policy},
		})
		configured <- err
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("configuration never reached its write boundary")
	}
	deleted := make(chan error, 1)
	pc := NewStoragePolicyClient(f.independent, nil)
	go func() { deleted <- pc.Delete(ctx, target) }()
	var earlyDelete *error
	select {
	case result := <-deleted:
		earlyDelete = &result
		if result == nil {
			finish()
			<-configured
			t.Fatal("policy deletion bypassed the configuration's database lock")
		}
	case <-time.After(30 * time.Millisecond):
	}
	finish()
	if err := <-configured; err != nil {
		t.Fatal("configuration did not commit", err)
	}
	if earlyDelete == nil {
		if err := <-deleted; err == nil {
			t.Fatal("policy referenced by the committed group was deleted")
		}
	}
	if _, err := f.client.StoragePolicy.Get(context.Background(), target.ID); err != nil {
		t.Fatal("committed JSON pool retained a missing policy", err)
	}
}

func TestEXTWeightedPolicyReadMappingNeverOpensReplacementTransaction(t *testing.T) {
	f := newStorageQuotaFixture(t, 1000)
	ctx := context.Background()
	root := NewUserClient(f.client)
	_, tx, txCtx, err := WithTx(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	_, child, _, err := WithTx(txCtx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
	inheritedCtx := context.WithValue(txCtx, TxCtx{}, child)
	for _, reused := range []context.Context{txCtx, inheritedCtx} {
		deadline, cancel := context.WithTimeout(reused, time.Second)
		if _, err := WithCurrentTx(deadline, root).GetClient().User.Query().Count(deadline); err != nil {
			cancel()
			t.Fatal("finished context opened or retained a transaction", err)
		}
		cancel()
	}
	if f.driver.DB().Stats().InUse != 0 {
		t.Fatal("read-only mapping leaked the fixture's single connection")
	}
}

func TestEXTWeightedPolicyCandidatesAreUncachedAndNeverSerializeCredentials(t *testing.T) {
	f := newStorageQuotaFixture(t, 1000)
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)
	pc := NewStoragePolicyClient(f.client, cache.NewMemoStore("", logger))
	secret := "synthetic-unit-secret-not-a-real-credential"
	if err := f.client.StoragePolicy.UpdateOne(f.policy).SetSecretKey(secret).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pc.GetPolicyByID(ctx, f.policy.ID); err != nil {
		t.Fatal(err)
	}
	g := *f.group
	g.Settings = &types.GroupSetting{EXTStoragePolicies: []types.EXTStoragePolicyAssignment{{PolicyID: f.policy.ID, Weight: 1}}}
	pool, err := EXTStoragePolicyCandidates(ctx, pc, &g)
	if err != nil || len(pool) != 1 || pool[0].Policy.SecretKey != secret {
		t.Fatal("current internal policy candidate is missing", err)
	}
	encoded, err := json.Marshal(pool)
	if err != nil || strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), "secret_key") {
		t.Fatal("internal weighted candidate leaked credentials", err)
	}
	if err := f.client.StoragePolicy.UpdateOne(f.policy).SetDeletedAt(time.Now()).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := EXTStoragePolicyCandidates(ctx, pc, &g); err == nil {
		t.Fatal("cached policy resurrected a deleted active assignment")
	}
	if err := ValidateEXTStoragePolicyReferences(ctx, f.client, g.Settings.EXTStoragePolicies); err == nil {
		t.Fatal("soft-deleted policy reference was accepted")
	}
}

func TestEXTWeightedPolicyRequiresSupportedConcreteDrivers(t *testing.T) {
	for _, driver := range []string{types.PolicyTypeLocal, types.PolicyTypeRemote, types.PolicyTypeOss,
		types.PolicyTypeCos, types.PolicyTypeS3, types.PolicyTypeObs, types.PolicyTypeQiniu,
		types.PolicyTypeUpyun, types.PolicyTypeOd} {
		if !EXTStoragePolicySupportsUploads(&ent.StoragePolicy{Type: driver}) {
			t.Fatal("implemented concrete driver was rejected", driver)
		}
	}
	f := newStorageQuotaFixture(t, 1000)
	ctx := context.Background()
	pc := NewStoragePolicyClient(f.client, nil)
	g := *f.group
	g.Settings = &types.GroupSetting{EXTStoragePolicies: []types.EXTStoragePolicyAssignment{{PolicyID: f.policy.ID, Weight: 1}}}
	for _, driver := range []string{"load_balance", "unknown-unit-driver"} {
		t.Run(driver, func(t *testing.T) {
			if err := f.client.StoragePolicy.UpdateOne(f.policy).SetType(driver).
				SetSettings(&types.PolicySetting{Relay: true}).Exec(ctx); err != nil {
				t.Fatal(err)
			}
			if err := ValidateEXTStoragePolicyReferences(ctx, f.client, g.Settings.EXTStoragePolicies); err == nil {
				t.Fatal("unsupported concrete driver entered administrator configuration")
			}
			if _, err := EXTStoragePolicyCandidates(ctx, pc, &g); err == nil {
				t.Fatal("runtime pool accepted an unsupported driver through relay")
			}
		})
	}
}
