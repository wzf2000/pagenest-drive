package main

import (
	"fmt"
	"os"
)

// Staged only into the standard-entry default-off candidate. The inherited
// pre-retention opt-in must fail before Cobra can open a configured database
// or listener, even when the environment variable was set to an empty value.
func init() {
	if _, present := os.LookupEnv("EXT_UPLOAD_RELOAD_LOCAL_ROOT"); present {
		fmt.Fprintln(os.Stderr, "PageNest: legacy upload reload activation is disabled in this build")
		os.Exit(78)
	}
}
