package fs

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/wzf2000/pagenest-drive/pkg/util"
)

// ErrInvalidImportSource marks a structural/security violation, not transient
// storage I/O. Import jobs must not automatically retry this class of error.
var ErrInvalidImportSource = errors.New("invalid import source")

// ValidatePhysicalRelativePath keeps a driver-supplied import name inside its
// logical destination. Do not clean an unsafe name into a different safe name:
// doing so could silently overwrite or alias another indexed object.
func ValidatePhysicalRelativePath(name string) error {
	if name == "" || name == "." || strings.ContainsAny(name, "\\\x00") || path.IsAbs(name) {
		return fmt.Errorf("invalid relative import path: %w", ErrInvalidImportSource)
	}
	for _, component := range strings.Split(name, "/") {
		if component == "" || component == "." || component == ".." {
			return fmt.Errorf("invalid relative import path component: %w", ErrInvalidImportSource)
		}
	}
	if len(name) >= 2 && name[1] == ':' && ((name[0] >= 'A' && name[0] <= 'Z') || (name[0] >= 'a' && name[0] <= 'z')) {
		return fmt.Errorf("drive-qualified import path is not relative: %w", ErrInvalidImportSource)
	}
	return nil
}

// RejectPreservedImportOverwrite prevents the common same-file version upload
// from regenerating an external source path (for example with {filename}).
// This is not a global filesystem sandbox or an immutable-source guarantee.
func RejectPreservedImportOverwrite(file File, policyID int, source string, localDestination ...bool) error {
	if file == nil {
		return nil
	}
	for _, entity := range file.Entities() {
		if entity.Model().RecycleOptions == nil || !entity.Model().RecycleOptions.UnlinkOnly {
			continue
		}
		aliases := entity.PolicyID() == policyID && entity.Source() == source
		if len(localDestination) > 0 && localDestination[0] {
			oldPath, oldErr := filepath.Abs(util.RelativePath(filepath.FromSlash(entity.Source())))
			newPath, newErr := filepath.Abs(util.RelativePath(filepath.FromSlash(source)))
			if oldErr != nil || newErr != nil {
				return ErrModified.WithError(fmt.Errorf("cannot resolve preserved import source"))
			}
			aliases = aliases || oldPath == newPath
		}
		if aliases {
			return ErrModified.WithError(fmt.Errorf("new version would overwrite a preserved import source"))
		}
	}
	return nil
}
