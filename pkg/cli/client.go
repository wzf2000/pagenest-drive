package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// APIError represents an error returned by the PageNest server API.
type APIError struct {
	HTTPStatus int
	Code       int
	Message    string
	Detail     string
}

func (e *APIError) Error() string {
	if e.Detail != "" && e.Detail != e.Message {
		return fmt.Sprintf("API error (status=%d, code=%d): %s (%s)", e.HTTPStatus, e.Code, e.Message, e.Detail)
	}
	if e.Message != "" {
		return fmt.Sprintf("API error (status=%d, code=%d): %s", e.HTTPStatus, e.Code, e.Message)
	}
	return fmt.Sprintf("API error (status=%d, code=%d)", e.HTTPStatus, e.Code)
}

// IsNotFound reports whether an APIError corresponds to HTTP 404 or code 404/40044.
func IsNotFound(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.HTTPStatus == http.StatusNotFound || apiErr.Code == 404 || apiErr.Code == 40044 || apiErr.Code == 40016
}

type apiEnvelope[T any] struct {
	Code  int    `json:"code"`
	Msg   string `json:"msg"`
	Error string `json:"error,omitempty"`
	Data  T      `json:"data"`
}

type WhoAmIUser struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Nick  string `json:"nick"`
	Group string `json:"group,omitempty"`
}

type WhoAmIToken struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"token_prefix"`
	Scopes      []string   `json:"scopes"`
	PathPrefix  string     `json:"path_prefix"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

type WhoAmIStorage struct {
	Used  int64 `json:"used"`
	Total int64 `json:"total"`
	Free  int64 `json:"free"`
}

type WhoAmIResponse struct {
	User     WhoAmIUser    `json:"user"`
	AuthType string        `json:"auth_type"`
	Token    *WhoAmIToken  `json:"token,omitempty"`
	Storage  WhoAmIStorage `json:"storage"`
}

type FileEntry struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	Type      string    `json:"type"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ListResponse struct {
	Path          string      `json:"path"`
	IsDir         bool        `json:"is_dir"`
	Items         []FileEntry `json:"items"`
	Page          int         `json:"page"`
	PageSize      int         `json:"page_size"`
	TotalItems    int         `json:"total_items,omitempty"`
	NextPageToken string      `json:"next_page_token,omitempty"`
}

type UploadResponse struct {
	File         FileEntry `json:"file"`
	Deduplicated bool      `json:"deduplicated"`
}

type RmResponse struct {
	Deleted   bool   `json:"deleted"`
	Path      string `json:"path"`
	Permanent bool   `json:"permanent"`
}

type ShareRequest struct {
	Path             string `json:"path"`
	Password         string `json:"password,omitempty"`
	ExpiresSeconds   int    `json:"expires_seconds,omitempty"`
	DeliveryMode     string `json:"delivery_mode,omitempty"`
	BurnAfterReading bool   `json:"burn_after_reading,omitempty"`
	RemainDownloads  int    `json:"remain_downloads,omitempty"`
}

type ShareResponse struct {
	ID               string     `json:"id"`
	URL              string     `json:"url"`
	Path             string     `json:"path"`
	IsPrivate        bool       `json:"is_private"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	DeliveryMode     string     `json:"delivery_mode"`
	BurnAfterReading bool       `json:"burn_after_reading"`
}

type SearchRequest struct {
	Query      string
	Extensions []string
	MinSize    int64
	MaxSize    int64
	Days       int
	Page       int
	PageSize   int
}

type SearchItem struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	VirtualPath string    `json:"virtual_path"`
	Ext         string    `json:"ext"`
	SnippetText string    `json:"snippet_text,omitempty"`
	MatchIn     string    `json:"match_in,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type SearchResponse struct {
	Items    []SearchItem `json:"items"`
	Total    int          `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"page_size"`
	Provider string       `json:"provider"`
}

// Client communicates with PageNest's /api/ext/v1/cli and search APIs using Go stdlib only.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient constructs a PageNest CLI HTTP client.
func NewClient(baseURL, token string, httpClient *http.Client) (*Client, error) {
	normURL, err := NormalizeBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("token cannot be empty")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Minute}
	}
	return &Client{
		baseURL:    normURL,
		token:      strings.TrimSpace(token),
		httpClient: httpClient,
	}, nil
}

func (c *Client) newRequest(ctx context.Context, method, endpoint string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "pagenest-cli/1.0")
	return req, nil
}

func doJSON[T any](ctx context.Context, c *Client, method, endpoint string, payload any) (T, error) {
	var zero T
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return zero, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := c.newRequest(ctx, method, endpoint, bodyReader)
	if err != nil {
		return zero, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return zero, err
	}
	defer resp.Body.Close()

	return decodeEnvelope[T](resp)
}

func decodeEnvelope[T any](resp *http.Response) (T, error) {
	var zero T
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return zero, fmt.Errorf("read response: %w", err)
	}
	var env apiEnvelope[T]
	if err := json.Unmarshal(bodyBytes, &env); err != nil {
		if resp.StatusCode >= 400 {
			return zero, &APIError{
				HTTPStatus: resp.StatusCode,
				Message:    strings.TrimSpace(string(bodyBytes)),
			}
		}
		return zero, fmt.Errorf("decode response: %w", err)
	}
	if resp.StatusCode >= 400 || env.Code != 0 {
		return zero, &APIError{
			HTTPStatus: resp.StatusCode,
			Code:       env.Code,
			Message:    env.Msg,
			Detail:     env.Error,
		}
	}
	return env.Data, nil
}

// WhoAmI fetches authenticated user, token metadata, and quota details.
func (c *Client) WhoAmI(ctx context.Context) (*WhoAmIResponse, error) {
	return doJSON[*WhoAmIResponse](ctx, c, http.MethodGet, "/api/ext/v1/cli/whoami", nil)
}

// List lists one page of entries at remotePath.
func (c *Client) List(ctx context.Context, remotePath string, page, pageSize int, pageToken string) (*ListResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(remotePath) != "" {
		q.Set("path", remotePath)
	}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if pageSize > 0 {
		q.Set("page_size", strconv.Itoa(pageSize))
	}
	if pageToken != "" {
		q.Set("next_page_token", pageToken)
	}
	endpoint := "/api/ext/v1/cli/ls"
	if encoded := q.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	return doJSON[*ListResponse](ctx, c, http.MethodGet, endpoint, nil)
}

// ListAll retrieves all pages under remotePath.
func (c *Client) ListAll(ctx context.Context, remotePath string) (*ListResponse, error) {
	const pageSize = 500
	first, err := c.List(ctx, remotePath, 1, pageSize, "")
	if err != nil {
		return nil, err
	}
	if !first.IsDir {
		return first, nil
	}
	all := append([]FileEntry(nil), first.Items...)
	seen := make(map[string]struct{}, len(all))
	for _, it := range all {
		seen[it.Path] = struct{}{}
	}

	nextToken := first.NextPageToken
	page := 2
	for {
		if nextToken == "" && (first.TotalItems == 0 || len(all) >= first.TotalItems) {
			break
		}
		if nextToken == "" && len(first.Items) < pageSize {
			break
		}
		nextResp, err := c.List(ctx, remotePath, page, pageSize, nextToken)
		if err != nil {
			return nil, err
		}
		added := 0
		for _, it := range nextResp.Items {
			if _, ok := seen[it.Path]; !ok {
				seen[it.Path] = struct{}{}
				all = append(all, it)
				added++
			}
		}
		if added == 0 || (nextResp.NextPageToken == "" && len(nextResp.Items) < pageSize) {
			break
		}
		nextToken = nextResp.NextPageToken
		page++
	}
	first.Items = all
	return first, nil
}

// Mkdir creates a directory on the server.
func (c *Client) Mkdir(ctx context.Context, remotePath string, parents bool) (*FileEntry, error) {
	return doJSON[*FileEntry](ctx, c, http.MethodPost, "/api/ext/v1/cli/mkdir", map[string]any{
		"path":    remotePath,
		"parents": parents,
	})
}

// UploadFile streams a local file to remoteFilePath with SHA-256 instant-dedup check.
func (c *Client) UploadFile(ctx context.Context, localPath, remoteFilePath string, overwrite bool) (*UploadResponse, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s is a directory", localPath)
	}

	shaHex, err := ComputeFileSHA256(localPath)
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	q := url.Values{}
	q.Set("path", remoteFilePath)
	q.Set("sha256", shaHex)
	if overwrite {
		q.Set("overwrite", "true")
	}

	req, err := c.newRequest(ctx, http.MethodPost, "/api/ext/v1/cli/upload?"+q.Encode(), f)
	if err != nil {
		return nil, err
	}
	req.ContentLength = info.Size()
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Content-SHA256", shaHex)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	return decodeEnvelope[*UploadResponse](resp)
}

// Download streams remotePath to localPath (or stdout if localPath == "-").
func (c *Client) Download(ctx context.Context, remotePath, localPath string, stdout io.Writer) (int64, string, error) {
	q := url.Values{}
	q.Set("path", remotePath)
	req, err := c.newRequest(ctx, http.MethodGet, "/api/ext/v1/cli/download?"+q.Encode(), nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		_, decErr := decodeEnvelope[any](resp)
		return 0, "", decErr
	}

	if localPath == "-" {
		n, err := io.Copy(stdout, resp.Body)
		return n, "-", err
	}

	target := strings.TrimSpace(localPath)
	baseName := path.Base(strings.ReplaceAll(remotePath, "\\", "/"))
	if baseName == "" || baseName == "." || baseName == "/" {
		baseName = "download.bin"
	}
	if target == "" {
		target = baseName
	} else if strings.HasSuffix(target, "/") || strings.HasSuffix(target, string(filepath.Separator)) {
		target = filepath.Join(target, baseName)
	} else if st, statErr := os.Stat(target); statErr == nil && st.IsDir() {
		target = filepath.Join(target, baseName)
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, "", err
	}

	tmp, err := os.CreateTemp(dir, ".pagenest-dl-*")
	if err != nil {
		return 0, "", err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	written, err := io.Copy(tmp, resp.Body)
	if err != nil {
		return 0, "", err
	}
	if err := tmp.Close(); err != nil {
		return 0, "", err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return 0, "", err
	}
	cleanup = false
	return written, target, nil
}

// Rm deletes a remote file or folder.
func (c *Client) Rm(ctx context.Context, remotePath string, permanent bool) (*RmResponse, error) {
	q := url.Values{}
	q.Set("path", remotePath)
	if permanent {
		q.Set("permanent", "true")
	}
	return doJSON[*RmResponse](ctx, c, http.MethodDelete, "/api/ext/v1/cli/rm?"+q.Encode(), nil)
}

// Share creates a share link for a remote file or folder.
func (c *Client) Share(ctx context.Context, req *ShareRequest) (*ShareResponse, error) {
	return doJSON[*ShareResponse](ctx, c, http.MethodPost, "/api/ext/v1/cli/share", req)
}

// Search executes full-text and metadata search.
func (c *Client) Search(ctx context.Context, req *SearchRequest) (*SearchResponse, error) {
	q := url.Values{}
	if req != nil {
		if strings.TrimSpace(req.Query) != "" {
			q.Set("q", req.Query)
		}
		for _, ext := range req.Extensions {
			if t := strings.TrimSpace(ext); t != "" {
				q.Add("ext", t)
			}
		}
		if req.MinSize > 0 {
			q.Set("min_size", strconv.FormatInt(req.MinSize, 10))
		}
		if req.MaxSize > 0 {
			q.Set("max_size", strconv.FormatInt(req.MaxSize, 10))
		}
		if req.Days > 0 {
			q.Set("days", strconv.Itoa(req.Days))
		}
		if req.Page > 0 {
			q.Set("page", strconv.Itoa(req.Page))
		}
		if req.PageSize > 0 {
			q.Set("page_size", strconv.Itoa(req.PageSize))
		}
	}
	endpoint := "/api/ext/v1/search/fulltext"
	if enc := q.Encode(); enc != "" {
		endpoint += "?" + enc
	}
	return doJSON[*SearchResponse](ctx, c, http.MethodGet, endpoint, nil)
}

// ComputeFileSHA256 computes lowercase SHA-256 hex digest of a local file.
func ComputeFileSHA256(localPath string) (string, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// NormalizeRemotePath canonicalizes a virtual PageNest path with a leading slash.
func NormalizeRemotePath(raw string) string {
	replaced := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if replaced == "" {
		return "/"
	}
	cleaned := path.Clean("/" + replaced)
	if !strings.HasPrefix(cleaned, "/") {
		return "/" + cleaned
	}
	return cleaned
}

// JoinRemotePath joins a base remote directory and relative child path cleanly.
func JoinRemotePath(base, rel string) string {
	normBase := NormalizeRemotePath(base)
	cleanRel := strings.TrimPrefix(strings.ReplaceAll(rel, "\\", "/"), "/")
	if cleanRel == "" || cleanRel == "." {
		return normBase
	}
	if normBase == "/" {
		return "/" + path.Clean(cleanRel)
	}
	return path.Clean(normBase + "/" + cleanRel)
}
