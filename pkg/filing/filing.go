package filing

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/util"
)

const (
	cacheTTLSeconds      = 600
	maxTemplateSegments  = 8
	maxTargetTemplateLen = 512
)

// RuleMatcher represents a compiled/normalized auto-filing rule for evaluation.
type RuleMatcher struct {
	ID             string
	FolderID       int
	Priority       int
	Extensions     []string
	NamePattern    string
	TargetTemplate string
}

// NormalizeExtensions cleans, deduplicates, and lowercases extension tokens (without leading dot).
func NormalizeExtensions(raw []string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		for _, part := range strings.Split(entry, ",") {
			clean := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), ".")))
			if clean == "" || strings.ContainsAny(clean, "\\/:*?\"<>| ") {
				continue
			}
			if _, ok := seen[clean]; ok {
				continue
			}
			seen[clean] = struct{}{}
			out = append(out, clean)
		}
	}
	return out
}

// ValidateNamePattern checks whether a pattern (optional glob, substring, or /regex/) is valid.
func ValidateNamePattern(pattern string) error {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" {
		return nil
	}
	if len(trimmed) > 255 {
		return fmt.Errorf("name_pattern must not exceed 255 characters")
	}
	if strings.HasPrefix(trimmed, "/") && strings.HasSuffix(trimmed, "/") && len(trimmed) >= 3 {
		expr := trimmed[1 : len(trimmed)-1]
		if _, err := regexp.Compile(expr); err != nil {
			return fmt.Errorf("invalid regex pattern: %w", err)
		}
		return nil
	}
	if strings.ContainsAny(trimmed, "*?[") {
		if _, err := path.Match(strings.ToLower(trimmed), "sample.txt"); err != nil {
			return fmt.Errorf("invalid glob pattern: %w", err)
		}
	}
	return nil
}

// ValidateTargetTemplate ensures a subfolder template stays safely inside the watched folder.
func ValidateTargetTemplate(tpl string) error {
	trimmed := strings.TrimSpace(tpl)
	if trimmed == "" {
		return fmt.Errorf("target_template is required")
	}
	if len(trimmed) > maxTargetTemplateLen {
		return fmt.Errorf("target_template exceeds maximum length")
	}
	if strings.Contains(trimmed, "\\") {
		return fmt.Errorf("target_template must use forward slashes")
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasSuffix(trimmed, "/") {
		return fmt.Errorf("target_template must be a relative subfolder path without leading or trailing slashes")
	}
	if strings.ContainsAny(trimmed, ":*?\"<>|") {
		return fmt.Errorf("target_template contains illegal path characters")
	}
	segments := strings.Split(trimmed, "/")
	if len(segments) > maxTemplateSegments {
		return fmt.Errorf("target_template exceeds maximum folder depth (%d)", maxTemplateSegments)
	}
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("target_template contains invalid path segment %q", seg)
		}
	}
	return nil
}

// MatchFileName checks whether fileName matches extensions and namePattern.
func MatchFileName(fileName string, exts []string, namePattern string) bool {
	base := path.Base(strings.ReplaceAll(fileName, "\\", "/"))
	if len(exts) > 0 {
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(base), "."))
		matchedExt := false
		for _, allowed := range exts {
			if strings.EqualFold(allowed, ext) {
				matchedExt = true
				break
			}
		}
		if !matchedExt {
			return false
		}
	}

	pat := strings.TrimSpace(namePattern)
	if pat == "" {
		return true
	}
	if strings.HasPrefix(pat, "/") && strings.HasSuffix(pat, "/") && len(pat) >= 3 {
		expr := pat[1 : len(pat)-1]
		re, err := regexp.Compile("(?i)" + expr)
		if err != nil {
			return false
		}
		return re.MatchString(base)
	}
	lowerBase := strings.ToLower(base)
	lowerPat := strings.ToLower(pat)
	if strings.ContainsAny(lowerPat, "*?[") {
		ok, err := path.Match(lowerPat, lowerBase)
		return err == nil && ok
	}
	return strings.Contains(lowerBase, lowerPat)
}

// RenderTargetTemplate expands placeholders ({YYYY}, {MM}, {DD}, {ext}, {EXT}, {name})
// into a sanitized relative subfolder path.
func RenderTargetTemplate(tpl string, fileName string, now time.Time) (string, error) {
	if err := ValidateTargetTemplate(tpl); err != nil {
		return "", err
	}
	if now.IsZero() {
		now = time.Now()
	}
	base := path.Base(strings.ReplaceAll(fileName, "\\", "/"))
	rawExt := strings.TrimPrefix(path.Ext(base), ".")
	extLower := strings.ToLower(rawExt)
	if extLower == "" {
		extLower = "other"
	}
	extUpper := strings.ToUpper(extLower)
	stem := strings.TrimSuffix(base, path.Ext(base))
	if stem == "" {
		stem = base
	}
	safeStem := sanitizeTemplateSegment(stem)
	if safeStem == "" {
		safeStem = "file"
	}

	replacer := strings.NewReplacer(
		"{YYYY}", now.Format("2006"),
		"{MM}", now.Format("01"),
		"{DD}", now.Format("02"),
		"{ext}", sanitizeTemplateSegment(extLower),
		"{EXT}", sanitizeTemplateSegment(extUpper),
		"{name}", safeStem,
	)

	rawSegments := strings.Split(strings.TrimSpace(tpl), "/")
	outSegments := make([]string, 0, len(rawSegments))
	for _, seg := range rawSegments {
		expanded := sanitizeTemplateSegment(replacer.Replace(seg))
		if expanded == "" || expanded == "." || expanded == ".." {
			return "", fmt.Errorf("rendered segment %q is empty or unsafe", seg)
		}
		outSegments = append(outSegments, expanded)
	}
	if len(outSegments) == 0 {
		return "", fmt.Errorf("rendered path is empty")
	}
	return strings.Join(outSegments, "/"), nil
}

func sanitizeTemplateSegment(seg string) string {
	replacer := strings.NewReplacer("\\", "_", "/", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	cleaned := strings.TrimSpace(replacer.Replace(seg))
	cleaned = strings.Trim(cleaned, ".")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return ""
	}
	runes := []rune(cleaned)
	if len(runes) > 120 {
		return string(runes[:120])
	}
	return cleaned
}

func userActiveCacheKey(userID int) string {
	return inventory.FilingRuleCachePrefix + "ua_" + strconv.Itoa(userID)
}

func folderRulesCacheKey(userID, folderID int) string {
	return inventory.FilingRuleCachePrefix + "fr_" + strconv.Itoa(userID) + "_" + strconv.Itoa(folderID)
}

func cacheDriver(dep dependency.Dep) cache.Driver {
	if dep == nil {
		return nil
	}
	return dep.KV()
}

// InvalidateUserCache clears HotKV/L2 entries for userID (and optional folderID) after rule mutations.
func InvalidateUserCache(dep dependency.Dep, userID int, folderID int) {
	kv := cacheDriver(dep)
	if kv == nil || userID <= 0 {
		return
	}
	_ = kv.Delete(inventory.FilingRuleCachePrefix, "ua_"+strconv.Itoa(userID))
	if folderID > 0 {
		_ = kv.Delete(inventory.FilingRuleCachePrefix, "fr_"+strconv.Itoa(userID)+"_"+strconv.Itoa(folderID))
	}
}

func hasAnyEnabledRules(ctx context.Context, dep dependency.Dep, store *inventory.FilingRuleStore, userID int) (bool, error) {
	kv := cacheDriver(dep)
	if kv != nil {
		if raw, ok := kv.Get(userActiveCacheKey(userID)); ok {
			if s, ok := raw.(string); ok {
				return s == "1", nil
			}
		}
	}
	has, err := store.HasAnyEnabledRulesForUser(ctx, userID)
	if err != nil {
		return false, err
	}
	if kv != nil {
		val := "0"
		if has {
			val = "1"
		}
		_ = kv.Set(userActiveCacheKey(userID), val, cacheTTLSeconds)
	}
	return has, nil
}

func loadEnabledFolderMatchers(ctx context.Context, dep dependency.Dep, store *inventory.FilingRuleStore, userID, folderID int) ([]RuleMatcher, error) {
	kv := cacheDriver(dep)
	if kv != nil {
		if raw, ok := kv.Get(folderRulesCacheKey(userID, folderID)); ok {
			if encoded, ok := raw.(string); ok {
				var cached []RuleMatcher
				if err := json.Unmarshal([]byte(encoded), &cached); err == nil {
					return cached, nil
				}
			}
		}
	}

	recs, err := store.ListEnabledRulesForFolder(ctx, userID, folderID)
	if err != nil {
		return nil, err
	}
	matchers := make([]RuleMatcher, 0, len(recs))
	for _, r := range recs {
		var exts []string
		if r.ExtensionsJSON != "" {
			_ = json.Unmarshal([]byte(r.ExtensionsJSON), &exts)
		}
		matchers = append(matchers, RuleMatcher{
			ID:             r.ID,
			FolderID:       r.FolderID,
			Priority:       r.Priority,
			Extensions:     NormalizeExtensions(exts),
			NamePattern:    r.NamePattern,
			TargetTemplate: r.TargetTemplate,
		})
	}
	if kv != nil {
		if encoded, err := json.Marshal(matchers); err == nil {
			_ = kv.Set(folderRulesCacheKey(userID, folderID), string(encoded), cacheTTLSeconds)
		}
	}
	return matchers, nil
}

// ApplyOnUpload evaluates opt-in folder auto-filing rules after a brand-new file upload completes.
// If no enabled rules exist for the user or target directory, it returns immediately with minimal/zero DB cost.
func ApplyOnUpload(ctx context.Context, dep dependency.Dep, fm manager.FileManager, actor *ent.User, file fs.File, isNewFile bool) fs.File {
	if !isNewFile || file == nil || actor == nil || inventory.IsAnonymousUser(actor) || dep == nil || dep.DBClient() == nil {
		return file
	}
	if file.Type() != types.FileTypeFile || file.IsSymbolic() {
		return file
	}
	uri := file.Uri(false)
	if uri == nil || uri.FileSystem() != constants.FileSystemMy {
		return file
	}

	store := inventory.NewFilingRuleStore(dep.DBClient())
	hasAny, err := hasAnyEnabledRules(ctx, dep, store, actor.ID)
	if err != nil || !hasAny {
		return file
	}

	fileClient := dep.FileClient()
	if fileClient == nil {
		return file
	}
	fileModel, err := fileClient.GetByID(ctx, file.ID())
	if err != nil || fileModel == nil || fileModel.FileChildren <= 0 {
		return file
	}

	matchers, err := loadEnabledFolderMatchers(ctx, dep, store, actor.ID, fileModel.FileChildren)
	if err != nil || len(matchers) == 0 {
		return file
	}

	var matchedRule *RuleMatcher
	for i := range matchers {
		if MatchFileName(file.Name(), matchers[i].Extensions, matchers[i].NamePattern) {
			matchedRule = &matchers[i]
			break
		}
	}
	if matchedRule == nil {
		return file
	}

	subpath, err := RenderTargetTemplate(matchedRule.TargetTemplate, file.Name(), time.Now())
	if err != nil || subpath == "" {
		return file
	}

	parentURI := uri.DirUri()
	dstFolderURI := parentURI.JoinRaw(subpath)

	workCtx := ctx
	if inventory.UserFromContext(workCtx) == nil {
		workCtx = context.WithValue(workCtx, inventory.UserCtx{}, actor)
	}

	m := fm
	if m == nil {
		m = manager.NewFileManager(dep, actor)
	}

	if _, err := m.Create(workCtx, dstFolderURI, types.FileTypeFolder); err != nil {
		if l := dep.Logger(); l != nil {
			l.Warning("Auto-filing failed creating target folder %q: %s", dstFolderURI.String(), err)
		}
		return file
	}

	currentURI := uri
	finalName := file.Name()
	if existing, getErr := m.Get(workCtx, dstFolderURI.Join(finalName)); getErr == nil && existing != nil {
		ext := filepath.Ext(finalName)
		stem := strings.TrimSuffix(finalName, ext)
		renamed := false
		for attempt := 0; attempt < 4; attempt++ {
			suffix, randErr := util.SecureRandomString(6)
			if randErr != nil {
				break
			}
			candidate := stem + "-" + strings.ToLower(suffix) + ext
			if _, checkErr := m.Get(workCtx, dstFolderURI.Join(candidate)); checkErr == nil {
				continue
			}
			if _, checkSrcErr := m.Get(workCtx, parentURI.Join(candidate)); checkSrcErr == nil {
				continue
			}
			renamedFile, renameErr := m.Rename(workCtx, currentURI, candidate)
			if renameErr == nil && renamedFile != nil {
				currentURI = renamedFile.Uri(false)
				finalName = candidate
				renamed = true
				break
			}
		}
		if !renamed {
			if l := dep.Logger(); l != nil {
				l.Warning("Auto-filing skipped %q due to filename collision in %q", file.Name(), dstFolderURI.String())
			}
			return file
		}
	}

	if err := m.MoveOrCopy(workCtx, []*fs.URI{currentURI}, dstFolderURI, false); err != nil {
		if l := dep.Logger(); l != nil {
			l.Warning("Auto-filing failed moving %q -> %q: %s", currentURI.String(), dstFolderURI.String(), err)
		}
		return file
	}

	moved, err := m.Get(workCtx, dstFolderURI.Join(finalName))
	if err != nil || moved == nil {
		return file
	}
	return moved
}
