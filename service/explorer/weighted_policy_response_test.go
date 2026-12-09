package explorer

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
)

type extPolicyEmptyParent struct{ fs.File }

func (extPolicyEmptyParent) IsNil() bool { return true }

func TestEXTWeightedPolicyAutoHintKeepsPublicPolicyWhitelist(t *testing.T) {
	hasher, err := hashid.New("weighted-policy-public-unit")
	if err != nil {
		t.Fatal(err)
	}
	policy := &ent.StoragePolicy{ID: 1, Name: "synthetic", Type: "local", AccessKey: "synthetic-ak", SecretKey: "synthetic-secret",
		Server: "https://synthetic-private-endpoint.test", BucketName: "synthetic-private-bucket", Settings: &types.PolicySetting{}}
	for _, auto := range []bool{false, true} {
		result := BuildListResponse(context.Background(), &ent.User{ID: 1}, nil, &fs.ListFileResult{
			Parent: extPolicyEmptyParent{}, Props: &fs.NavigatorProps{Capability: &boolset.BooleanSet{}},
			StoragePolicy: policy, EXTServerAuto: auto,
		}, hasher)
		encoded, err := json.Marshal(result.StoragePolicy)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{policy.AccessKey, policy.SecretKey, policy.Server, policy.BucketName, "access_key", "secret_key"} {
			if strings.Contains(string(encoded), secret) {
				t.Fatal("ordinary policy response leaked a private field")
			}
		}
		if strings.Contains(string(encoded), "ext_server_auto") != auto {
			t.Fatal("auto hint must be additive and omitted for the legacy case", string(encoded))
		}
	}
	session := BuildUploadSessionResponse(&fs.UploadCredential{StoragePolicy: policy}, hasher)
	if session.StoragePolicy.EXTServerAuto {
		t.Fatal("a pinned real session policy retained the auto-selection hint")
	}
}
