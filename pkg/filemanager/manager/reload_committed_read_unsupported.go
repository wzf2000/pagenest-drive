//go:build !linux || !go1.24

package manager

import (
	"context"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
)

// The retained storage service cannot be composed on unsupported builds.
// Keep the ordinary source resolver unchanged there.
func (*manager) withReloadCommittedRead(_ context.Context, _ fs.Entity, _ *ent.StoragePolicy,
	handler driver.Handler) (driver.Handler, error) {
	return handler, nil
}
