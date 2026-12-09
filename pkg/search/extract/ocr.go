package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/pkg/webhook"
)

const (
	// DefaultOCRTimeoutSec bounds optional OCR execution per scanned PDF.
	DefaultOCRTimeoutSec = 45
	// MaxOCRTimeoutSec caps admin-configured OCR timeout.
	MaxOCRTimeoutSec = 180
	// DefaultOCRMaxPDFBytes caps scanned PDF size sent to optional OCR (20 MiB).
	DefaultOCRMaxPDFBytes int64 = 20 * 1024 * 1024
	// MaxOCRMaxPDFBytes caps admin-configured OCR file size limit (100 MiB).
	MaxOCRMaxPDFBytes int64 = 100 * 1024 * 1024
	maxOCRResponseBytes     = 4 * 1024 * 1024
)

var (
	// ErrOCRUnavailable indicates OCR is disabled or not configured.
	ErrOCRUnavailable = errors.New("ocr provider is disabled or unconfigured")
	// ErrOCRSizeExceeded indicates a PDF exceeded the configured OCR byte limit.
	ErrOCRSizeExceeded = errors.New("pdf exceeds configured ocr size limit")
	// ErrOCRUnsafeCommand indicates a local OCR command hook failed safety checks.
	ErrOCRUnsafeCommand = errors.New("unsafe ocr command configuration")
)

// OCRRequest describes a scanned PDF payload passed to an OCRProvider.
type OCRRequest struct {
	Filename string
	FileID   int
	Data     []byte
}

// OCRResult holds extracted UTF-8 text returned by an OCRProvider.
type OCRResult struct {
	Text     string
	Provider string
}

// OCRProvider abstracts optional external HTTP or controlled local command OCR engines.
type OCRProvider interface {
	Name() string
	RecognizePDF(ctx context.Context, req *OCRRequest) (*OCRResult, error)
}

// OCRConfig describes admin-configured optional OCR settings.
type OCRConfig struct {
	Enabled             bool
	Mode                string // "http" (default) | "command"
	Endpoint            string
	Token               string
	Command             string
	Timeout             time.Duration
	MaxPDFBytes         int64
	AllowPrivateNetwork bool
	LookupIP            func(ctx context.Context, host string) ([]net.IP, error)
}

// NewOCRProvider constructs an OCRProvider when cfg.Enabled is true, or returns (nil, nil) when disabled.
func NewOCRProvider(cfg OCRConfig) (OCRProvider, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultOCRTimeoutSec * time.Second
	}
	if timeout > MaxOCRTimeoutSec*time.Second {
		timeout = MaxOCRTimeoutSec * time.Second
	}
	maxBytes := cfg.MaxPDFBytes
	if maxBytes <= 0 {
		maxBytes = DefaultOCRMaxPDFBytes
	}
	if maxBytes > MaxOCRMaxPDFBytes {
		maxBytes = MaxOCRMaxPDFBytes
	}

	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		if strings.TrimSpace(cfg.Endpoint) != "" {
			mode = "http"
		} else if strings.TrimSpace(cfg.Command) != "" {
			mode = "command"
		} else {
			mode = "http"
		}
	}

	switch mode {
	case "http":
		ep := strings.TrimSpace(cfg.Endpoint)
		if ep == "" {
			return nil, fmt.Errorf("%w: endpoint is required in http mode", ErrOCRUnavailable)
		}
		return &HTTPOcrProvider{
			Endpoint:            ep,
			Token:               strings.TrimSpace(cfg.Token),
			Timeout:             timeout,
			MaxPDFBytes:         maxBytes,
			AllowPrivateNetwork: cfg.AllowPrivateNetwork,
			LookupIP:            cfg.LookupIP,
		}, nil
	case "command":
		bin, args, err := ParseControlledOCRCommand(cfg.Command)
		if err != nil {
			return nil, err
		}
		return &CommandOCRProvider{
			Binary:      bin,
			Args:        args,
			Timeout:     timeout,
			MaxPDFBytes: maxBytes,
		}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported ocr mode %q", ErrOCRUnavailable, mode)
	}
}

// HTTPOcrProvider calls an external HTTP OCR endpoint via multipart/form-data ("file").
type HTTPOcrProvider struct {
	Endpoint            string
	Token               string
	Timeout             time.Duration
	MaxPDFBytes         int64
	AllowPrivateNetwork bool
	LookupIP            func(ctx context.Context, host string) ([]net.IP, error)
}

func (p *HTTPOcrProvider) Name() string {
	return "http-ocr"
}

func (p *HTTPOcrProvider) RecognizePDF(ctx context.Context, req *OCRRequest) (*OCRResult, error) {
	if req == nil || len(req.Data) == 0 {
		return nil, errors.New("empty pdf payload")
	}
	maxBytes := p.MaxPDFBytes
	if maxBytes <= 0 {
		maxBytes = DefaultOCRMaxPDFBytes
	}
	if int64(len(req.Data)) > maxBytes {
		return nil, ErrOCRSizeExceeded
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = DefaultOCRTimeoutSec * time.Second
	}

	policy := webhook.SSRFPolicy{
		AllowPrivateForTest: p.AllowPrivateNetwork,
		LookupIP:            p.LookupIP,
	}
	if _, err := webhook.ValidateTargetURL(ctx, p.Endpoint, policy); err != nil {
		return nil, err
	}

	var bodyBuf bytes.Buffer
	mw := multipart.NewWriter(&bodyBuf)
	filename := filepath.Base(strings.TrimSpace(req.Filename))
	if filename == "" || filename == "." || filename == string(filepath.Separator) {
		filename = "document.pdf"
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return nil, fmt.Errorf("create multipart payload: %w", err)
	}
	if _, err := fw.Write(req.Data); err != nil {
		return nil, fmt.Errorf("write multipart payload: %w", err)
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("finalize multipart payload: %w", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, p.Endpoint, &bodyBuf)
	if err != nil {
		return nil, fmt.Errorf("build ocr request: %w", err)
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	httpReq.Header.Set("Accept", "application/json, text/plain")
	if p.Token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.Token)
	}

	client := webhook.NewSafeHTTPClient(timeout, policy)
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("ocr request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxOCRResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read ocr response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ocr endpoint returned HTTP %d", resp.StatusCode)
	}

	text := extractTextFromOCRResponse(respBytes, resp.Header.Get("Content-Type"))
	sanitized := SanitizeAndTruncate(text, MaxIndexedTextBytes)
	if sanitized == "" {
		return nil, errors.New("ocr endpoint returned empty text")
	}
	return &OCRResult{
		Text:     sanitized,
		Provider: p.Name(),
	}, nil
}

func extractTextFromOCRResponse(raw []byte, contentType string) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	if strings.Contains(strings.ToLower(contentType), "application/json") || (trimmed[0] == '{' || trimmed[0] == '[') {
		var obj struct {
			Text    string `json:"text"`
			Content string `json:"content"`
			Pages   []struct {
				Text    string `json:"text"`
				Content string `json:"content"`
			} `json:"pages"`
			Data *struct {
				Text    string `json:"text"`
				Content string `json:"content"`
			} `json:"data"`
		}
		if err := json.Unmarshal(trimmed, &obj); err == nil {
			if strings.TrimSpace(obj.Text) != "" {
				return obj.Text
			}
			if strings.TrimSpace(obj.Content) != "" {
				return obj.Content
			}
			if obj.Data != nil {
				if strings.TrimSpace(obj.Data.Text) != "" {
					return obj.Data.Text
				}
				if strings.TrimSpace(obj.Data.Content) != "" {
					return obj.Data.Content
				}
			}
			if len(obj.Pages) > 0 {
				var b strings.Builder
				for _, p := range obj.Pages {
					part := strings.TrimSpace(p.Text)
					if part == "" {
						part = strings.TrimSpace(p.Content)
					}
					if part != "" {
						if b.Len() > 0 {
							b.WriteByte('\n')
						}
						b.WriteString(part)
					}
				}
				return b.String()
			}
		}
	}
	return string(trimmed)
}

// ParseControlledOCRCommand splits a command hook safely without invoking a shell.
// It rejects shell metacharacters so only direct executable invocations are permitted.
func ParseControlledOCRCommand(raw string) (string, []string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil, fmt.Errorf("%w: empty command", ErrOCRUnsafeCommand)
	}
	if strings.ContainsAny(trimmed, ";|&$`><\r\n\x00") {
		return "", nil, fmt.Errorf("%w: shell metacharacters are not allowed", ErrOCRUnsafeCommand)
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return "", nil, fmt.Errorf("%w: empty command", ErrOCRUnsafeCommand)
	}
	bin := fields[0]
	if err := validateOCRBinary(bin); err != nil {
		return "", nil, err
	}
	return bin, fields[1:], nil
}

func validateOCRBinary(bin string) error {
	trimmed := strings.TrimSpace(bin)
	if trimmed == "" {
		return fmt.Errorf("%w: empty binary", ErrOCRUnsafeCommand)
	}
	if strings.ContainsAny(trimmed, ";|&$`><\r\n\x00") {
		return fmt.Errorf("%w: unsafe binary name", ErrOCRUnsafeCommand)
	}
	base := strings.ToLower(filepath.Base(trimmed))
	if base == "sh" || base == "bash" || base == "zsh" || base == "dash" || base == "cmd" || base == "cmd.exe" || base == "powershell" || base == "pwsh" {
		return fmt.Errorf("%w: shell wrappers are not permitted", ErrOCRUnsafeCommand)
	}
	return nil
}

// CommandOCRProvider invokes a controlled local binary directly (no shell) on a bounded temp PDF file.
type CommandOCRProvider struct {
	Binary      string
	Args        []string
	Timeout     time.Duration
	MaxPDFBytes int64
}

func (p *CommandOCRProvider) Name() string {
	return "command-ocr"
}

func (p *CommandOCRProvider) RecognizePDF(ctx context.Context, req *OCRRequest) (*OCRResult, error) {
	if req == nil || len(req.Data) == 0 {
		return nil, errors.New("empty pdf payload")
	}
	maxBytes := p.MaxPDFBytes
	if maxBytes <= 0 {
		maxBytes = DefaultOCRMaxPDFBytes
	}
	if int64(len(req.Data)) > maxBytes {
		return nil, ErrOCRSizeExceeded
	}
	if err := validateOCRBinary(p.Binary); err != nil {
		return nil, err
	}
	for _, a := range p.Args {
		if strings.ContainsAny(a, ";|&$`><\r\n\x00") {
			return nil, fmt.Errorf("%w: unsafe argument", ErrOCRUnsafeCommand)
		}
	}

	tmpFile, err := os.CreateTemp("", "pagenest-ocr-*.pdf")
	if err != nil {
		return nil, fmt.Errorf("create temporary pdf for ocr: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()
	if _, err := tmpFile.Write(req.Data); err != nil {
		_ = tmpFile.Close()
		return nil, fmt.Errorf("write temporary pdf for ocr: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return nil, fmt.Errorf("close temporary pdf for ocr: %w", err)
	}

	args := make([]string, 0, len(p.Args)+1)
	replacedPlaceholder := false
	for _, a := range p.Args {
		if strings.Contains(a, "{file}") {
			args = append(args, strings.ReplaceAll(a, "{file}", tmpPath))
			replacedPlaceholder = true
		} else {
			args = append(args, a)
		}
	}
	if !replacedPlaceholder {
		args = append(args, tmpPath)
	}

	timeout := p.Timeout
	if timeout <= 0 {
		timeout = DefaultOCRTimeoutSec * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, p.Binary, args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, max: maxOCRResponseBytes}
	cmd.Stderr = &limitedWriter{buf: &stderr, max: 32 * 1024}

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ocr command failed: %w", err)
	}

	sanitized := SanitizeAndTruncate(stdout.String(), MaxIndexedTextBytes)
	if sanitized == "" {
		return nil, errors.New("ocr command produced empty text")
	}
	return &OCRResult{
		Text:     sanitized,
		Provider: p.Name(),
	}, nil
}

type limitedWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.buf.Len() < w.max {
		remain := w.max - w.buf.Len()
		if len(p) > remain {
			w.buf.Write(p[:remain])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}
