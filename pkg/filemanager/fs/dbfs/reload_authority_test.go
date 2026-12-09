package dbfs

import (
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
)

func TestReloadAuthorityTargetCanonicalPersonalNamespace(t *testing.T) {
	const owner = "Owner42"
	const want = "cloudreve://my/File%20Space/%E6%96%87.txt"
	for _, value := range []string{want, "cloudreve://Owner42@my/File%20Space/%e6%96%87.txt"} {
		u, err := url.Parse(value)
		if err != nil {
			t.Fatal(err)
		}
		canonical, parts, ok := reloadAuthorityTarget(&fs.URI{U: u}, owner)
		if !ok || canonical != want || !reflect.DeepEqual(parts, []string{"File Space", "文.txt"}) {
			t.Fatalf("unexpected canonical target: %q %v %v", canonical, parts, ok)
		}
	}
	for _, value := range []string{
		"cloudreve://Other@my/a", "cloudreve://Owner42:@my/a", "cloudreve://share/a", "cloudreve://trash/a", "cloudreve://MY/a",
		"cloudreve://my:1234/a", "cloudreve://my", "cloudreve://my/", "cloudreve://my/a/", "cloudreve://my//a", "cloudreve://my/a/../b",
		"cloudreve://my/a/%2e/b", "cloudreve://my/a%2fb", "cloudreve://my/a%2Fb", "cloudreve://my/a%5Cb", "cloudreve://my/a%00b",
		"cloudreve://my/a%ff", "cloudreve://my/a?", "cloudreve://my/a?name=b", "cloudreve://my/a#x", "cloudreve:my/a",
		"cloudreve://my/" + strings.Repeat("x/", reloadAuthorityMaxDepth) + "y", "cloudreve://my/" + strings.Repeat("x", reloadAuthorityMaxPath),
	} {
		u, err := url.Parse(value)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, ok := reloadAuthorityTarget(&fs.URI{U: u}, owner); ok {
			t.Errorf("unexpected admitted URI of length %d: %.80s", len(value), value)
		}
	}
}

func TestReloadAuthorityPolicyIdentityIncludesSourceAndConfiguration(t *testing.T) {
	when := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	policy := &ent.StoragePolicy{
		ID: 1, Type: types.PolicyTypeLocal, UpdatedAt: when, DirNameRule: "local/{uid}", FileNameRule: "{randomkey8}_{originname}",
		Settings: &types.PolicySetting{ChunkSize: 1024, PreAllocate: true, FileType: []string{"txt"}},
	}
	const source = "local/owner/object.txt"
	take := func(p *ent.StoragePolicy, s string) string {
		t.Helper()
		hash, err := reloadAuthorityPolicyHash(p, s)
		if err != nil || len(hash) != 64 {
			t.Fatalf("policy identity unavailable: %v", err)
		}
		return hash
	}
	start := take(policy, source)
	timezone := *policy
	timezone.UpdatedAt = when.In(time.FixedZone("other", 3600))
	if take(&timezone, source) != start {
		t.Fatal("same policy timestamp instant changed its identity")
	}
	if take(policy, source+".alternate") == start {
		t.Fatal("storage locator substitution did not change bound identity")
	}
	for _, change := range []func(*ent.StoragePolicy){
		func(p *ent.StoragePolicy) { p.ID++ }, func(p *ent.StoragePolicy) { p.NodeID++ },
		func(p *ent.StoragePolicy) { p.UpdatedAt = when.Add(time.Second) },
		func(p *ent.StoragePolicy) { p.DirNameRule += "-different" }, func(p *ent.StoragePolicy) { p.FileNameRule += "-different" },
		func(p *ent.StoragePolicy) { p.Settings.ChunkSize++ }, func(p *ent.StoragePolicy) { p.Settings.PreAllocate = false },
		func(p *ent.StoragePolicy) { p.Settings.Relay = true }, func(p *ent.StoragePolicy) { p.Settings.FileType = []string{"md"} },
	} {
		changed := *policy
		settings := *policy.Settings
		changed.Settings = &settings
		change(&changed)
		if take(&changed, source) == start {
			t.Fatal("changed policy reused prior bound identity")
		}
	}
}

func TestReloadAuthorityPolicySelectionNeverAdoptsAnotherAssignment(t *testing.T) {
	base := &ent.Group{StoragePolicyID: 1}
	if !reloadAuthorityGroupAllows(base, 1) || reloadAuthorityGroupAllows(base, 2) || reloadAuthorityGroupAllows(nil, 1) {
		t.Fatal("single group assignment not enforced")
	}
	pool := &ent.Group{StoragePolicyID: 1, Settings: &types.GroupSetting{EXTStoragePolicies: []types.EXTStoragePolicyAssignment{
		{PolicyID: 1, Weight: 0}, {PolicyID: 2, Weight: 4},
	}}}
	if reloadAuthorityGroupAllows(pool, 1) || !reloadAuthorityGroupAllows(pool, 2) || reloadAuthorityGroupAllows(pool, 3) {
		t.Fatal("explicit direct-policy eligibility in weighted group not enforced")
	}
	pool.Settings.EXTStoragePolicies = append(pool.Settings.EXTStoragePolicies, types.EXTStoragePolicyAssignment{PolicyID: 2, Weight: 7})
	if reloadAuthorityGroupAllows(pool, 2) {
		t.Fatal("invalid group assignments accepted")
	}
}
