package constants

import "testing"

// This test is copied only to the private standard builder's staged source.
// It observes the resolved globals with the same linker arguments and tag
// tuple as the real entry, without invoking Cloudreve, a config, or a DB.
func TestEXTStandardLinkedVersion(t *testing.T) {
	if BackendVersion != "4.3.0" || LastCommit != "1cdccf5" || IsPro != "false" || IsProBool {
		t.Fatalf("unexpected linked standard entry version: backend=%q commit=%q pro=%q", BackendVersion, LastCommit, IsPro)
	}
	t.Log("EXT linked standard entry: backend=4.3.0 commit=1cdccf5 edition=free")
}
