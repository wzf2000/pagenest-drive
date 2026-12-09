package manager

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/util"
)

type physicalWalker interface {
	WalkPhysical(context.Context, string, driver.ListProgressFunc, bool, func(fs.PhysicalObject) error) error
}

// ValidateImportSource makes the new opt-in safe mode explicit. Legacy clients
// retain their administrator-selected external source semantics; historical
// jobs without these flags are not silently reinterpreted as policy-scoped.
func (l *manager) ValidateImportSource(ctx context.Context, source string, policyID int, scoped bool) error {
	policy, err := l.dep.StoragePolicyClient().GetPolicyByID(ctx, policyID)
	if err != nil {
		return err
	}
	if !scoped {
		if preserve, _ := ctx.Value(inventory.PreserveImportSource{}).(bool); preserve && policy.Type != types.PolicyTypeLocal {
			return fmt.Errorf("preserved-source import currently supports local policies only: %w", fs.ErrInvalidImportSource)
		}
		return nil
	}
	if policy.Type != types.PolicyTypeLocal {
		return fmt.Errorf("scoped import currently supports local storage policies only: %w", fs.ErrInvalidImportSource)
	}
	return validateScopedLocalImport(policy.DirNameRule, source)
}

func validateScopedLocalImport(rule, source string) error {
	if strings.TrimSpace(source) == "" || strings.ContainsAny(source, "\\\x00") {
		return fmt.Errorf("invalid scoped source path: %w", fs.ErrInvalidImportSource)
	}
	for _, part := range strings.Split(filepath.ToSlash(source), "/") {
		if part == ".." {
			return fmt.Errorf("scoped source must not contain parent traversal: %w", fs.ErrInvalidImportSource)
		}
	}
	root := filepath.FromSlash(rule)
	if placeholder := strings.IndexByte(root, '{'); placeholder >= 0 {
		prefix := root[:placeholder]
		if prefix == "" {
			return fmt.Errorf("storage policy has no static import root: %w", fs.ErrInvalidImportSource)
		}
		if !strings.HasSuffix(prefix, string(filepath.Separator)) {
			prefix = filepath.Dir(prefix)
		}
		root = prefix
	}
	if root == "" || filepath.Clean(root) == "." || filepath.Clean(root) == string(filepath.Separator) {
		return fmt.Errorf("storage policy has an ambiguous import root: %w", fs.ErrInvalidImportSource)
	}
	root, err := filepath.Abs(util.RelativePath(root))
	if err != nil {
		return err
	}
	source, err = filepath.Abs(util.RelativePath(filepath.FromSlash(source)))
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(root, source)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("scoped source is outside the storage policy root: %w", fs.ErrInvalidImportSource)
	}
	for name := source; ; name = filepath.Dir(name) {
		info, err := os.Lstat(name)
		if err != nil {
			return fmt.Errorf("cannot inspect scoped source: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("scoped source path contains a symbolic link: %w", fs.ErrInvalidImportSource)
		}
		if name == source && !info.IsDir() {
			return fmt.Errorf("scoped import source must be a directory: %w", fs.ErrInvalidImportSource)
		}
		if filepath.Dir(name) == name {
			break
		}
	}
	return nil
}

// WalkPhysical is an optional streaming extension. Other storage drivers retain
// their existing List contract. The local walker avoids a whole-tree object
// slice, although WalkDir still buffers directory entries. Cloud provider
// pagination is not claimed to be streaming.
func (l *manager) WalkPhysical(ctx context.Context, source string, policyID int, recursive bool, progress driver.ListProgressFunc, visit func(fs.PhysicalObject) error) error {
	policy, err := l.dep.StoragePolicyClient().GetPolicyByID(ctx, policyID)
	if err != nil {
		return err
	}
	handler, err := l.GetStorageDriver(ctx, policy)
	if err != nil {
		return err
	}
	checkedVisit := func(object fs.PhysicalObject) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fs.ValidatePhysicalRelativePath(object.RelativePath); err != nil {
			return err
		}
		return visit(object)
	}
	if walker, ok := handler.(physicalWalker); ok {
		return walker.WalkPhysical(ctx, source, progress, recursive, checkedVisit)
	}
	objects, err := handler.List(ctx, source, progress, recursive)
	if err != nil {
		return err
	}
	for _, object := range objects {
		if err := checkedVisit(object); err != nil {
			return err
		}
	}
	return nil
}

func validateLocalImportObject(policy *ent.StoragePolicy, object fs.PhysicalObject) error {
	if policy.Type != types.PolicyTypeLocal {
		return nil
	}
	name, err := filepath.Abs(object.Source)
	if err != nil {
		return fmt.Errorf("invalid local import source: %w", err)
	}
	for component := name; ; component = filepath.Dir(component) {
		info, err := os.Lstat(component)
		if err != nil {
			return fmt.Errorf("cannot inspect local import source: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symbolic import source components are not supported: %w", fs.ErrInvalidImportSource)
		}
		if component == name && (!info.Mode().IsRegular() || info.Size() != object.Size || !info.ModTime().Equal(object.LastModify)) {
			return fmt.Errorf("local import source changed after enumeration")
		}
		if filepath.Dir(component) == component {
			break
		}
	}
	return nil
}

func sameImportedObject(existing fs.File, policyID int, source fs.PhysicalObject, requirePreserve ...bool) bool {
	if existing == nil || existing.Type() != types.FileTypeFile || existing.IsSymbolic() {
		return false
	}
	entity := existing.PrimaryEntity()
	if entity == nil || entity.UploadSessionID() != nil || entity.PolicyID() != policyID || entity.Source() != source.Source || entity.Size() != source.Size {
		return false
	}
	options := entity.Model().RecycleOptions
	if len(requirePreserve) > 0 && requirePreserve[0] && (options == nil || !options.UnlinkOnly) {
		return false
	}
	if options != nil && options.EXTImportSourceMtime != nil {
		// A stamped record must match the source exactly even on a legacy
		// request. Never fall back to updated_at for an invalid or changed stamp.
		return options.UnlinkOnly && !options.EXTImportSourceMtime.IsZero() && !source.LastModify.IsZero() &&
			options.EXTImportSourceMtime.Equal(source.LastModify)
	}
	// Legacy records keep their original predicate. A match does not upgrade
	// an unstamped entity, and fractions already lost from updated_at cannot
	// be recovered here.
	return source.LastModify.IsZero() || entity.UpdatedAt().Truncate(time.Millisecond).Equal(source.LastModify.Truncate(time.Millisecond))
}
