package share

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/service/explorer"
)

func extShareTestHasher(t *testing.T) hashid.Encoder {
	t.Helper()
	hasher, err := hashid.New("named-share-response-synthetic")
	if err != nil {
		t.Fatal(err)
	}
	return hasher
}

func extShareEnabled(value bool) *bool { return &value }

func TestEXTRestrictedShareRequestUsesOptionalTypedUserIDs(t *testing.T) {
	hasher := extShareTestHasher(t)
	access, err := decodeEXTShareAccess(nil, hasher)
	if err != nil || access != nil {
		t.Fatal("absent access request no longer preserves the existing configuration", err)
	}
	access, err = decodeEXTShareAccess(&EXTShareAccessRequest{Enabled: extShareEnabled(false), UserIDs: []string{"invalid-ignored-id"}}, hasher)
	if err != nil || access == nil || access.Enabled || len(access.UserIDs) != 0 {
		t.Fatal("explicit public request retained recipients or required their IDs", err)
	}
	ids := []int{700011, 700019}
	encoded := []string{hashid.EncodeUserID(hasher, ids[0]), hashid.EncodeUserID(hasher, ids[1])}
	access, err = decodeEXTShareAccess(&EXTShareAccessRequest{Enabled: extShareEnabled(true), UserIDs: encoded}, hasher)
	if err != nil || access == nil || !access.Enabled || !reflect.DeepEqual(access.UserIDs, ids) {
		t.Fatal("typed user IDs were not decoded in the supplied order", err)
	}
	access, err = decodeEXTShareAccess(&EXTShareAccessRequest{Enabled: extShareEnabled(true), UserIDs: []string{}}, hasher)
	if err != nil || access == nil || !access.Enabled || len(access.UserIDs) != 0 {
		t.Fatal("enabled empty request was not retained as deny-all", err)
	}
	var input EXTShareAccessRequest
	if err := json.Unmarshal([]byte(`{"enabled":true,"user_ids":[700011]}`), &input); err == nil {
		t.Fatal("external recipient request accepted raw database integer IDs")
	}
}

func TestEXTRestrictedShareRequestRequiresExplicitEnabledInPresentObject(t *testing.T) {
	hasher := extShareTestHasher(t)
	for _, scenario := range []struct {
		name        string
		payload     string
		wantError   bool
		wantAbsent  bool
		wantEnabled bool
	}{
		{name: "entire-field-absent", payload: `{}`, wantAbsent: true},
		{name: "entire-field-null", payload: `{"ext_access":null}`, wantAbsent: true},
		{name: "empty-object", payload: `{"ext_access":{}}`, wantError: true},
		{name: "only-recipient-list", payload: `{"ext_access":{"user_ids":[]}}`, wantError: true},
		{name: "enabled-null", payload: `{"ext_access":{"enabled":null}}`, wantError: true},
		{name: "explicit-public", payload: `{"ext_access":{"enabled":false}}`},
		{name: "explicit-owner-only", payload: `{"ext_access":{"enabled":true,"user_ids":[]}}`, wantEnabled: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var input ShareCreateService
			if err := json.Unmarshal([]byte(scenario.payload), &input); err != nil {
				t.Fatal("invalid JSON test fixture", err)
			}
			access, err := decodeEXTShareAccess(input.EXTAccess, hasher)
			if (err != nil) != scenario.wantError {
				t.Fatal("present access object did not require a non-null enabled value", err)
			}
			if scenario.wantError {
				return
			}
			if (access == nil) != scenario.wantAbsent {
				t.Fatal("absent/null whole field was confused with an explicit public update")
			}
			if access != nil && (access.Enabled != scenario.wantEnabled || len(access.UserIDs) != 0) {
				t.Fatal("explicit enabled value or the empty recipient semantics changed")
			}
		})
	}
}

func TestEXTRestrictedShareRequestRejectsWrongTypeDuplicateAndOversizedIDs(t *testing.T) {
	hasher := extShareTestHasher(t)
	zero, err := hasher.Encode([]int{0, hashid.UserID})
	if err != nil {
		t.Fatal(err)
	}
	valid := hashid.EncodeUserID(hasher, 700011)
	for name, ids := range map[string][]string{
		"empty": {""}, "malformed": {"not-a-user-id"},
		"zero": {zero}, "file-type": {hashid.EncodeFileID(hasher, 700011)},
		"policy-type": {hashid.EncodePolicyID(hasher, 700011)}, "duplicate": {valid, valid},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeEXTShareAccess(&EXTShareAccessRequest{Enabled: extShareEnabled(true), UserIDs: ids}, hasher); err == nil {
				t.Fatal("invalid external recipient identifier was accepted")
			}
		})
	}
	maximum := make([]string, 32)
	for i := range maximum {
		maximum[i] = hashid.EncodeUserID(hasher, i+1)
	}
	if access, err := decodeEXTShareAccess(&EXTShareAccessRequest{Enabled: extShareEnabled(true), UserIDs: maximum}, hasher); err != nil || access == nil || len(access.UserIDs) != 32 {
		t.Fatal("valid 32-recipient request was rejected", err)
	}
	oversized := append(append([]string(nil), maximum...), hashid.EncodeUserID(hasher, 33))
	for _, enabled := range []bool{true, false} {
		if _, err := decodeEXTShareAccess(&EXTShareAccessRequest{Enabled: extShareEnabled(enabled), UserIDs: oversized}, hasher); err == nil {
			t.Fatal("oversized request bypassed the recipient bound", enabled)
		}
	}
}

func extShareResponseFixture(t *testing.T) (*ent.Share, *ent.User, *ent.User, *ent.User, hashid.Encoder, *url.URL) {
	t.Helper()
	owner := &ent.User{ID: 500101, Nick: "synthetic-owner", Email: "owner@example.test", Status: user.StatusActive, Settings: &types.UserSetting{}}
	reader := &ent.User{ID: 700011, Nick: "synthetic-reader", Email: "recipient-must-not-be-disclosed@example.test", Status: user.StatusActive, Settings: &types.UserSetting{}}
	anonymous := &ent.User{ID: 0, Settings: &types.UserSetting{}}
	source := &ent.File{ID: 500031, Name: "restricted-folder", FileChildren: 42, OwnerID: owner.ID, Type: int(types.FileTypeFolder)}
	shared := &ent.Share{ID: 500041, Props: &types.ShareProps{ShareView: true,
		EXTAccess: &types.EXTShareAccess{Enabled: true, UserIDs: []int{reader.ID, 700019}}}}
	shared.SetUser(owner)
	shared.SetFile(source)
	if err := inventory.IsValidShare(shared); err != nil {
		t.Fatal("invalid synthetic share fixture", err)
	}
	base, err := url.Parse("https://share-test.example.test/")
	if err != nil {
		t.Fatal(err)
	}
	return shared, owner, reader, anonymous, extShareTestHasher(t), base
}

func TestEXTRestrictedShareOwnerManagementListOnlyReturnsHashedRecipientIDs(t *testing.T) {
	shared, owner, reader, anonymous, hasher, base := extShareResponseFixture(t)
	result := &inventory.ListShareResult{Shares: []*ent.Share{shared}}
	for _, scenario := range []struct {
		name     string
		actor    *ent.User
		unlocked bool
		allowed  bool
	}{
		{name: "owner-unlocked", actor: owner, unlocked: true, allowed: true},
		{name: "owner-public-profile", actor: owner, unlocked: false},
		{name: "recipient-unlocked", actor: reader, unlocked: true},
		{name: "recipient-locked", actor: reader, unlocked: false},
		{name: "anonymous-unlocked", actor: anonymous, unlocked: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			response := BuildListShareResponse(result, hasher, base, scenario.actor, scenario.unlocked)
			if len(response.Shares) > 1 || (scenario.allowed && len(response.Shares) != 1) {
				t.Fatal("owner management list lost its share or a response duplicated it")
			}
			var access *explorer.EXTShareAccessResponse
			if len(response.Shares) == 1 {
				access = response.Shares[0].EXTAccess
			}
			if (access != nil) != scenario.allowed {
				t.Fatal("recipient list escaped the owner's unlocked management view")
			}
			encoded, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), reader.Email) || strings.Contains(string(encoded), `"props"`) {
				t.Fatal("share response included a recipient email or raw internal props")
			}
			if !scenario.allowed {
				if strings.Contains(string(encoded), `"ext_access"`) || strings.Contains(string(encoded), `"user_ids"`) {
					t.Fatal("non-management response disclosed recipient identities")
				}
				return
			}
			var document struct {
				Shares []struct {
					Access map[string]json.RawMessage `json:"ext_access"`
				} `json:"shares"`
			}
			if err := json.Unmarshal(encoded, &document); err != nil {
				t.Fatal(err)
			}
			if len(document.Shares[0].Access) != 2 {
				t.Fatal("named access response included fields outside the public whitelist")
			}
			var userIDs []string
			if err := json.Unmarshal(document.Shares[0].Access["user_ids"], &userIDs); err != nil {
				t.Fatal("recipient IDs were serialized as database integers", err)
			}
			if !access.Enabled || len(userIDs) != len(shared.Props.EXTAccess.UserIDs) {
				t.Fatal("management access response lost its enabled flag or recipients")
			}
			for index, raw := range userIDs {
				actual, err := hasher.Decode(raw, hashid.UserID)
				if err != nil || actual != shared.Props.EXTAccess.UserIDs[index] {
					t.Fatal("management response did not use typed hashed user IDs", err)
				}
			}
		})
	}
}

func TestEXTRestrictedSharePublicInfoNeverSerializesRecipientList(t *testing.T) {
	shared, owner, reader, anonymous, hasher, base := extShareResponseFixture(t)
	for _, actor := range []*ent.User{owner, reader, anonymous} {
		for _, unlocked := range []bool{false, true} {
			t.Run(fmt.Sprintf("actor-%d-unlocked-%t", actor.ID, unlocked), func(t *testing.T) {
				response := explorer.BuildShare(shared, base, hasher, actor, owner,
					shared.Edges.File.Name, types.FileTypeFolder, unlocked, false)
				encoded, err := json.Marshal(response)
				if err != nil {
					t.Fatal(err)
				}
				if response.EXTAccess != nil || strings.Contains(string(encoded), `"ext_access"`) ||
					strings.Contains(string(encoded), `"user_ids"`) || strings.Contains(string(encoded), reader.Email) {
					t.Fatal("public share information serialized a recipient list")
				}
			})
		}
	}
}

func TestEXTRestrictedShareOwnerExtendedAttachmentRequiresExplicitManagementAndOwnership(t *testing.T) {
	shared, owner, reader, anonymous, hasher, base := extShareResponseFixture(t)
	wantIDs := []string{hashid.EncodeUserID(hasher, reader.ID), hashid.EncodeUserID(hasher, 700019)}
	for _, scenario := range []struct {
		name       string
		actor      *ent.User
		management bool
		allowed    bool
	}{
		{name: "owner-extended", actor: owner, management: true, allowed: true},
		{name: "owner-extended-false", actor: owner},
		{name: "owner-default-public-info", actor: owner, management: false},
		{name: "nonowner-extended", actor: reader, management: true},
		{name: "nonowner-default", actor: reader},
		{name: "anonymous-extended", actor: anonymous, management: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			info := explorer.BuildShare(shared, base, hasher, scenario.actor, owner,
				shared.Edges.File.Name, types.FileTypeFolder, true, false)
			if info.EXTAccess != nil {
				t.Fatal("default public builder already contained recipient identities")
			}
			attachEXTShareAccess(info, shared, scenario.actor, hasher, scenario.management)
			if (info.EXTAccess != nil) != scenario.allowed {
				t.Fatal("extended attachment ignored explicit management or the real owner identity")
			}
			encoded, err := json.Marshal(info)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), reader.Email) {
				t.Fatal("extended attachment disclosed recipient email data")
			}
			if !scenario.allowed {
				if strings.Contains(string(encoded), `"ext_access"`) || strings.Contains(string(encoded), `"user_ids"`) {
					t.Fatal("non-management extended response disclosed recipient IDs")
				}
				return
			}
			if !info.EXTAccess.Enabled || !reflect.DeepEqual(info.EXTAccess.UserIDs, wantIDs) {
				t.Fatal("owner extended response omitted typed hashed recipients")
			}
		})
	}
	// Missing inputs cannot accidentally manufacture a management attachment.
	attachEXTShareAccess(nil, shared, owner, hasher, true)
	for _, missing := range []struct {
		shared *ent.Share
		actor  *ent.User
	}{
		{shared: nil, actor: owner}, {shared: shared, actor: nil},
	} {
		info := &explorer.Share{}
		attachEXTShareAccess(info, missing.shared, missing.actor, hasher, true)
		if info.EXTAccess != nil {
			t.Fatal("incomplete authorization inputs attached recipient identities")
		}
	}
}

func TestEXTRestrictedShareRecipientLookupRateIsBoundedPerOwnerAndMinute(t *testing.T) {
	// Real requests cannot use negative actor IDs. Touch and remove only this
	// test's reserved key; do not reset the process-wide limiter's other owners.
	const testOwnerID = -1937068174
	recipientLookups.Lock()
	_, exists := recipientLookups.owners[testOwnerID]
	recipientLookups.Unlock()
	if exists {
		t.Fatal("reserved rate-limit test key is unexpectedly in use")
	}
	t.Cleanup(func() {
		recipientLookups.Lock()
		delete(recipientLookups.owners, testOwnerID)
		recipientLookups.Unlock()
	})
	now := time.Date(2037, 1, 2, 3, 4, 5, 0, time.UTC)
	for i := 0; i < 20; i++ {
		if !allowRecipientLookup(testOwnerID, now) {
			t.Fatal("rate limiter rejected a request within its documented minute budget", i)
		}
	}
	if allowRecipientLookup(testOwnerID, now) || allowRecipientLookup(testOwnerID, now.Add(59*time.Second)) {
		t.Fatal("21st lookup or a lookup before minute rollover was accepted")
	}
	if !allowRecipientLookup(testOwnerID, now.Add(time.Minute)) {
		t.Fatal("new minute did not restore the recipient lookup budget")
	}
}
