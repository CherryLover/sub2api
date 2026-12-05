package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var (
	_ service.UsageRequestMetadataReader       = (*usageLogRepository)(nil)
	_ service.UsageRequestMetadataCleanupStore = (*usageCleanupRepository)(nil)
)

const usageRequestMetadataWriteTimeout = 5 * time.Second

func bindUsageRequestMetadata(meta *service.UsageRequestMetadata, usageLogID int64, requestID string, createdAt time.Time) *service.UsageRequestMetadata {
	if meta == nil || usageLogID <= 0 {
		return nil
	}
	cp := meta.Clone()
	cp.UsageLogID = usageLogID
	if strings.TrimSpace(cp.RequestID) == "" && strings.TrimSpace(requestID) != "" {
		cp.RequestID = strings.TrimSpace(requestID)
	}
	if cp.CreatedAt.IsZero() {
		if !createdAt.IsZero() {
			cp.CreatedAt = createdAt
		} else {
			cp.CreatedAt = time.Now().UTC()
		}
	}
	cp.Normalize()
	return cp
}

func (r *usageLogRepository) writeRequestMetadataAsync(items []*service.UsageRequestMetadata) {
	if r == nil || len(items) == 0 {
		return
	}
	valid := make([]*service.UsageRequestMetadata, 0, len(items))
	for _, item := range items {
		if item == nil || item.UsageLogID <= 0 {
			continue
		}
		cp := item.Clone()
		if cp.CreatedAt.IsZero() {
			cp.CreatedAt = time.Now().UTC()
		}
		cp.Normalize()
		valid = append(valid, cp)
	}
	if len(valid) == 0 {
		return
	}

	var exec sqlExecutor
	if r.db != nil {
		exec = r.db
	} else {
		exec = r.sql
	}
	if exec == nil {
		return
	}

	go func(executor sqlExecutor, batch []*service.UsageRequestMetadata) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.LegacyPrintf("repository.usage_request_metadata", "panic while writing usage_request_metadata: %v", rec)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), usageRequestMetadataWriteTimeout)
		defer cancel()
		if err := insertUsageRequestMetadataBatch(ctx, executor, batch); err != nil {
			logger.LegacyPrintf("repository.usage_request_metadata", "write usage_request_metadata failed (count=%d): %v", len(batch), err)
		}
	}(exec, valid)
}

func insertUsageRequestMetadataBatch(ctx context.Context, sqlq sqlExecutor, items []*service.UsageRequestMetadata) error {
	if sqlq == nil || len(items) == 0 {
		return nil
	}
	const colsPerRow = 14
	var query strings.Builder
	_, _ = query.WriteString(`
		INSERT INTO usage_request_metadata (
			usage_log_id,
			request_id,
			is_compact,
			compact_mode,
			compact_session_key,
			pre_compact_context_bytes,
			post_compact_context_bytes,
			message_count,
			system_chars,
			tools_count,
			tools_chars,
			request_body_bytes,
			prompt_preview,
			created_at
		) VALUES `)

	args := make([]any, 0, len(items)*colsPerRow)
	argPos := 1
	written := 0
	for _, item := range items {
		if item == nil || item.UsageLogID <= 0 {
			continue
		}
		cp := item.Clone()
		if cp.CreatedAt.IsZero() {
			cp.CreatedAt = time.Now().UTC()
		}
		cp.Normalize()
		if written > 0 {
			_ = query.WriteByte(',')
		}
		_ = query.WriteByte('(')
		for i := 0; i < colsPerRow; i++ {
			if i > 0 {
				_ = query.WriteByte(',')
			}
			_ = query.WriteByte('$')
			_, _ = query.WriteString(strconv.Itoa(argPos))
			argPos++
		}
		_ = query.WriteByte(')')
		args = append(args,
			cp.UsageLogID,
			cp.RequestID,
			cp.IsCompact,
			cp.CompactMode,
			cp.CompactSessionKey,
			cp.PreCompactContextBytes,
			cp.PostCompactContextBytes,
			cp.MessageCount,
			cp.SystemChars,
			cp.ToolsCount,
			cp.ToolsChars,
			cp.RequestBodyBytes,
			cp.PromptPreview,
			cp.CreatedAt,
		)
		written++
	}
	if written == 0 {
		return nil
	}
	_, _ = query.WriteString(` ON CONFLICT (usage_log_id) DO NOTHING`)
	_, err := sqlq.ExecContext(ctx, query.String(), args...)
	return err
}

// GetRequestMetadataByUsageLogIDs batch-loads usage_request_metadata rows for the given usage_log_ids.
func (r *usageLogRepository) GetRequestMetadataByUsageLogIDs(ctx context.Context, usageLogIDs []int64) (map[int64]*service.UsageRequestMetadata, error) {
	result := make(map[int64]*service.UsageRequestMetadata)
	if r == nil || r.sql == nil || len(usageLogIDs) == 0 {
		return result, nil
	}

	uniqueIDs := make([]int64, 0, len(usageLogIDs))
	seen := make(map[int64]struct{}, len(usageLogIDs))
	for _, id := range usageLogIDs {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return result, nil
	}

	query := `
		SELECT
			usage_log_id,
			request_id,
			is_compact,
			compact_mode,
			compact_session_key,
			pre_compact_context_bytes,
			post_compact_context_bytes,
			message_count,
			system_chars,
			tools_count,
			tools_chars,
			request_body_bytes,
			prompt_preview,
			created_at
		FROM usage_request_metadata
		WHERE usage_log_id = ANY($1)
	`

	rows, err := r.sql.QueryContext(ctx, query, pq.Array(uniqueIDs))
	if err != nil {
		return nil, fmt.Errorf("query usage_request_metadata by ids: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var m service.UsageRequestMetadata
		if err := rows.Scan(
			&m.UsageLogID,
			&m.RequestID,
			&m.IsCompact,
			&m.CompactMode,
			&m.CompactSessionKey,
			&m.PreCompactContextBytes,
			&m.PostCompactContextBytes,
			&m.MessageCount,
			&m.SystemChars,
			&m.ToolsCount,
			&m.ToolsChars,
			&m.RequestBodyBytes,
			&m.PromptPreview,
			&m.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan usage_request_metadata: %w", err)
		}
		metaCopy := m
		result[metaCopy.UsageLogID] = &metaCopy
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate usage_request_metadata rows: %w", err)
	}
	return result, nil
}

// DeleteExpiredUsageRequestMetadataBatch deletes up to limit expired usage_request_metadata
// rows created before cutoff in a single bounded transaction.
func (r *usageCleanupRepository) DeleteExpiredUsageRequestMetadataBatch(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	if r == nil || r.sql == nil || limit <= 0 {
		return 0, nil
	}
	query := `
		WITH expired AS (
			SELECT usage_log_id
			FROM usage_request_metadata
			WHERE created_at < $1
			ORDER BY created_at ASC
			LIMIT $2
		)
		DELETE FROM usage_request_metadata
		WHERE usage_log_id IN (SELECT usage_log_id FROM expired)
	`
	res, err := r.sql.ExecContext(ctx, query, cutoff, limit)
	if err != nil {
		return 0, fmt.Errorf("delete expired usage_request_metadata batch: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, fmt.Errorf("usage_request_metadata rows affected: %w", err)
	}
	return affected, nil
}
