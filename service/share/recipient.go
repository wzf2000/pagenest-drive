package share

import (
	"fmt"
	"net/mail"
	"strings"
	"sync"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/constants"
	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	entuser "github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs/dbfs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/gin-gonic/gin"
)

type EXTShareRecipientService struct {
	URI   string `json:"uri" binding:"required,max=4096"`
	Email string `json:"email" binding:"required,max=254"`
}

type EXTShareRecipientResponse struct {
	ID       string `json:"id"`
	Nickname string `json:"nickname"`
}

type recipientLookupWindow struct {
	start time.Time
	count int
}

// This narrowly scoped process-local limiter adds no global site settings or
// dependency. Bound both enumeration rate and retained cardinality.
var recipientLookups = struct {
	sync.Mutex
	owners map[int]recipientLookupWindow
}{owners: make(map[int]recipientLookupWindow)}

func allowRecipientLookup(ownerID int, now time.Time) bool {
	recipientLookups.Lock()
	defer recipientLookups.Unlock()
	w := recipientLookups.owners[ownerID]
	if now.Sub(w.start) >= time.Minute {
		w = recipientLookupWindow{start: now}
	}
	if w.count >= 20 {
		return false
	}
	if _, exists := recipientLookups.owners[ownerID]; !exists && len(recipientLookups.owners) >= 10000 {
		for id, window := range recipientLookups.owners {
			if now.Sub(window.start) >= time.Minute {
				delete(recipientLookups.owners, id)
			}
		}
		if len(recipientLookups.owners) >= 10000 {
			return false
		}
	}
	w.count++
	recipientLookups.owners[ownerID] = w
	return true
}

func (s *EXTShareRecipientService) Resolve(c *gin.Context) (*EXTShareRecipientResponse, error) {
	d := dependency.FromContext(c)
	actor := inventory.UserFromContext(c)
	if actor == nil || inventory.IsAnonymousUser(actor) {
		return nil, serializer.NewError(serializer.CodeCheckLogin, "Login required", nil)
	}
	if actor.Edges.Group == nil || actor.Edges.Group.Permissions == nil || !actor.Edges.Group.Permissions.Enabled(int(types.GroupPermissionShare)) {
		return nil, serializer.NewError(serializer.CodeGroupNotAllowed, "Group permission denied", nil)
	}
	uri, err := fs.NewUriFromString(s.URI)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid file URI", nil)
	}
	uid := hashid.EncodeUserID(d.HashIDEncoder(), actor.ID)
	if uri.FileSystem() != constants.FileSystemMy || uri.ID(uid) != uid || uri.Password() != "" || uri.U.RawQuery != "" || uri.U.Fragment != "" {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Only the file owner can select share recipients", nil)
	}
	m := manager.NewFileManager(d, actor)
	defer m.Recycle()
	source, err := m.Get(c, uri, dbfs.WithRequiredCapabilities(dbfs.NavigatorCapabilityShare), dbfs.WithNotRoot())
	if err != nil || source == nil || source.OwnerID() != actor.ID || source.IsSymbolic() || source.Owner() == nil || source.Owner().Status != entuser.StatusActive {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Only the file owner can select share recipients", nil)
	}
	email := strings.TrimSpace(s.Email)
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > 254 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid recipient email", nil)
	}
	if !allowRecipientLookup(actor.ID, time.Now()) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Recipient lookup rate limit exceeded", nil)
	}
	// No prefix/fuzzy search and no administrative API is exposed here. A
	// missing, disabled, deleted, or self recipient has the same response.
	recipient, err := d.DBClient().User.Query().Where(entuser.EmailEqualFold(email), entuser.StatusEQ(entuser.StatusActive),
		entuser.DeletedAtIsNil(), entuser.IDNEQ(actor.ID)).Only(c)
	if err != nil {
		if !ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve share recipient", fmt.Errorf("recipient lookup failed"))
		}
		return nil, serializer.NewError(serializer.CodeNotFound, "Recipient not found", nil)
	}
	return &EXTShareRecipientResponse{ID: hashid.EncodeUserID(d.HashIDEncoder(), recipient.ID), Nickname: recipient.Nick}, nil
}
