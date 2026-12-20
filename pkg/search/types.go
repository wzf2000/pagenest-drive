package search

import (
	"context"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
)

// SearchProvider defines the pluggable backend interface for indexing and querying file contents.
type SearchProvider interface {
	Name() string
	Index(ctx context.Context, doc *Document) error
	Delete(ctx context.Context, fileID int) error
	Search(ctx context.Context, query *Query) (*Result, error)
	Stats(ctx context.Context, ownerID int) (*Stats, error)
}

// Document represents a normalized file text payload ready for indexing.
type Document struct {
	FileID        int
	OwnerID       int
	FileName      string
	ContentText   string
	ContentSHA256 string
	Extractor     string
	IndexedAt     time.Time
}

// Query specifies owner-scoped full-text search filters and pagination.
type Query struct {
	OwnerID          int
	Keyword          string
	Extensions       []string
	MinSize          int64
	MaxSize          int64
	MaxSizeZero      bool
	ModifiedDays     int
	ModifiedAfter    *time.Time
	ModifiedBefore   *time.Time
	Starred          *bool
	FilterPathPrefix string
	PathPrefix       string
	Page             int
	PageSize         int
}

// Hit represents a matched active file with path, metadata, and highlighted snippet.
type Hit struct {
	FileID          int
	File            *ent.File
	FileName        string
	VirtualPath     string
	ParentPath      string
	Ext             string
	Size            int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
	PrimaryEntityID int
	Snippet         string
	SnippetText     string
	MatchedTerms    []string
	MatchIn         string // "name", "content", or "both"
	Extractor       string
	Score           float64
}

// Result holds a paginated full-text search response.
type Result struct {
	Hits     []Hit
	Total    int
	Page     int
	PageSize int
	Provider string
}

// Stats summarizes index state for a given owner.
type Stats struct {
	IndexedCount  int        `json:"indexed_count"`
	Provider      string     `json:"provider"`
	Reindexing    bool       `json:"reindexing"`
	LastIndexedAt *time.Time `json:"last_indexed_at,omitempty"`
}
