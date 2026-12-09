package ext

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/auditlog"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/audit"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

type (
	AuditLogDTO struct {
		ID            string         `json:"id"`
		ActorUserID   *int           `json:"actor_user_id,omitempty"`
		ActorEmail    string         `json:"actor_email,omitempty"`
		Action        string         `json:"action"`
		Category      string         `json:"category"`
		TargetType    string         `json:"target_type,omitempty"`
		TargetID      string         `json:"target_id,omitempty"`
		TargetName    string         `json:"target_name,omitempty"`
		Outcome       string         `json:"outcome"`
		IPAddress     string         `json:"ip_address,omitempty"`
		UserAgent     string         `json:"user_agent,omitempty"`
		CorrelationID string         `json:"correlation_id,omitempty"`
		Details       map[string]any `json:"details,omitempty"`
		CreatedAt     time.Time      `json:"created_at"`
	}

	AuditLogFilterInput struct {
		Query       string
		Category    string
		Action      string
		Outcome     string
		ActorUserID *int
		From        *time.Time
		To          *time.Time
		Page        int
		PageSize    int
	}

	AuditLogListResponse struct {
		Items      []AuditLogDTO                `json:"items"`
		Pagination *inventory.PaginationResults `json:"pagination"`
	}
)

// RecordAudit emits an audit event asynchronously if an AuditRecorder is attached to context.
func RecordAudit(ctx context.Context, entry audit.Entry) {
	if ctx == nil {
		return
	}
	rawDep := ctx.Value(dependency.DepCtx{})
	dep, ok := rawDep.(dependency.Dep)
	if !ok || dep == nil {
		return
	}
	rec := dep.AuditRecorder()
	if rec == nil {
		return
	}
	rec.Record(ctx, entry)
}

// SanitizeCSVCell mitigates spreadsheet formula injection (=, +, -, @, tab, CR).
func SanitizeCSVCell(value string) string {
	if value == "" {
		return ""
	}
	check := strings.TrimLeft(value, " \t\r\n")
	if isFormulaPrefix(value[0]) || (check != "" && isFormulaPrefix(check[0])) {
		return "'" + value
	}
	return value
}

func isFormulaPrefix(b byte) bool {
	switch b {
	case '=', '+', '-', '@', '\t', '\r':
		return true
	default:
		return false
	}
}

func ListAuditLogs(ctx context.Context, filter *AuditLogFilterInput) (*AuditLogListResponse, error) {
	dep := dependency.FromContext(ctx)
	if dep.AuditRecorder() != nil {
		// Wait briefly if needed? No, query is fast and read-only; caller may flush in tests.
	}
	args := toInventoryAuditArgs(filter)
	items, pagination, err := dep.AuditLogClient().List(ctx, args)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list audit logs", err)
	}
	hasher := dep.HashIDEncoder()
	dtos := make([]AuditLogDTO, 0, len(items))
	for _, item := range items {
		dtos = append(dtos, buildAuditLogDTO(item, hasher))
	}
	return &AuditLogListResponse{
		Items:      dtos,
		Pagination: pagination,
	}, nil
}

func StreamAuditLogsExport(ctx context.Context, w io.Writer, filter *AuditLogFilterInput, format string) error {
	dep := dependency.FromContext(ctx)
	client := dep.AuditLogClient()
	hasher := dep.HashIDEncoder()
	args := toInventoryAuditArgs(filter)

	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "csv":
		cw := csv.NewWriter(w)
		header := []string{
			"id", "created_at", "actor_user_id", "actor_email",
			"category", "action", "outcome",
			"target_type", "target_id", "target_name",
			"ip_address", "user_agent", "correlation_id", "details",
		}
		if err := cw.Write(header); err != nil {
			return err
		}

		beforeID := 0
		for {
			batch, err := client.ListBatchForExport(ctx, args, beforeID, 500)
			if err != nil {
				return err
			}
			if len(batch) == 0 {
				break
			}
			for _, item := range batch {
				dto := buildAuditLogDTO(item, hasher)
				actorIDStr := ""
				if dto.ActorUserID != nil {
					actorIDStr = strconv.Itoa(*dto.ActorUserID)
				}
				detailsStr := ""
				if len(dto.Details) > 0 {
					if raw, mErr := json.Marshal(dto.Details); mErr == nil {
						detailsStr = string(raw)
					}
				}
				row := []string{
					SanitizeCSVCell(dto.ID),
					dto.CreatedAt.UTC().Format(time.RFC3339),
					actorIDStr,
					SanitizeCSVCell(dto.ActorEmail),
					SanitizeCSVCell(dto.Category),
					SanitizeCSVCell(dto.Action),
					SanitizeCSVCell(dto.Outcome),
					SanitizeCSVCell(dto.TargetType),
					SanitizeCSVCell(dto.TargetID),
					SanitizeCSVCell(dto.TargetName),
					SanitizeCSVCell(dto.IPAddress),
					SanitizeCSVCell(dto.UserAgent),
					SanitizeCSVCell(dto.CorrelationID),
					SanitizeCSVCell(detailsStr),
				}
				if err := cw.Write(row); err != nil {
					return err
				}
				beforeID = item.ID
			}
			cw.Flush()
			if err := cw.Error(); err != nil {
				return err
			}
		}
		cw.Flush()
		return cw.Error()

	case "json":
		bw := bufio.NewWriter(w)
		if _, err := bw.WriteString("["); err != nil {
			return err
		}
		first := true
		beforeID := 0
		for {
			batch, err := client.ListBatchForExport(ctx, args, beforeID, 500)
			if err != nil {
				return err
			}
			if len(batch) == 0 {
				break
			}
			for _, item := range batch {
				dto := buildAuditLogDTO(item, hasher)
				encoded, err := json.Marshal(dto)
				if err != nil {
					return err
				}
				if !first {
					if _, err := bw.WriteString(","); err != nil {
						return err
					}
				}
				first = false
				if _, err := bw.Write(encoded); err != nil {
					return err
				}
				beforeID = item.ID
			}
			if err := bw.Flush(); err != nil {
				return err
			}
		}
		if _, err := bw.WriteString("]\n"); err != nil {
			return err
		}
		return bw.Flush()

	default:
		return serializer.NewError(serializer.CodeParamErr, fmt.Sprintf("Unsupported audit export format %q", format), nil)
	}
}

func toInventoryAuditArgs(filter *AuditLogFilterInput) *inventory.ListAuditLogArgs {
	if filter == nil {
		return &inventory.ListAuditLogArgs{Page: 1, PageSize: 25}
	}
	outcome := strings.ToLower(strings.TrimSpace(filter.Outcome))
	if outcome != "" && outcome != string(auditlog.OutcomeSuccess) && outcome != string(auditlog.OutcomeDenied) && outcome != string(auditlog.OutcomeError) {
		outcome = ""
	}
	return &inventory.ListAuditLogArgs{
		Query:       filter.Query,
		Category:    filter.Category,
		Action:      filter.Action,
		Outcome:     outcome,
		ActorUserID: filter.ActorUserID,
		From:        filter.From,
		To:          filter.To,
		Page:        filter.Page,
		PageSize:    filter.PageSize,
	}
}

func buildAuditLogDTO(a *ent.AuditLog, hasher hashid.Encoder) AuditLogDTO {
	idStr := strconv.Itoa(a.ID)
	if hasher != nil {
		if encoded := hashid.EncodeAuditLogID(hasher, a.ID); encoded != "" {
			idStr = encoded
		}
	}
	return AuditLogDTO{
		ID:            idStr,
		ActorUserID:   a.ActorUserID,
		ActorEmail:    a.ActorEmail,
		Action:        a.Action,
		Category:      a.Category,
		TargetType:    a.TargetType,
		TargetID:      a.TargetID,
		TargetName:    a.TargetName,
		Outcome:       string(a.Outcome),
		IPAddress:     a.IPAddress,
		UserAgent:     a.UserAgent,
		CorrelationID: a.CorrelationID,
		Details:       a.Details,
		CreatedAt:     a.CreatedAt,
	}
}
