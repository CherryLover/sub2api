package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

type stubUsageMetadataCleanupRepo struct {
	UsageCleanupRepository
	batches   []int64
	callCount int
	errAtCall int
	lastLimit int
}

func (s *stubUsageMetadataCleanupRepo) DeleteExpiredUsageRequestMetadataBatch(ctx context.Context, _ time.Time, limit int) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	s.callCount++
	s.lastLimit = limit
	if s.errAtCall > 0 && s.callCount == s.errAtCall {
		return 0, errors.New("db error")
	}
	idx := s.callCount - 1
	if idx >= len(s.batches) {
		return 0, nil
	}
	return s.batches[idx], nil
}

func TestUsageCleanupService_CleanupExpiredUsageRequestMetadata(t *testing.T) {
	repo := &stubUsageMetadataCleanupRepo{
		batches: []int64{2000, 2000, 350},
	}
	svc := &UsageCleanupService{
		repo:                     repo,
		metadataCleanupBatchSize: 2000,
		metadataRetentionDays:    DefaultUsageRequestMetadataRetentionDays,
	}

	deleted, err := svc.CleanupExpiredUsageRequestMetadata(context.Background())
	require.NoError(t, err)
	require.Equal(t, int64(4350), deleted)
	require.Equal(t, 3, repo.callCount)
	require.Equal(t, 2000, repo.lastLimit)
}

func TestUsageCleanupService_CleanupExpiredUsageRequestMetadata_ContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	repo := &stubUsageMetadataCleanupRepo{
		batches: []int64{2000},
	}
	svc := &UsageCleanupService{
		repo:                     repo,
		metadataCleanupBatchSize: 2000,
	}

	deleted, err := svc.CleanupExpiredUsageRequestMetadata(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, int64(0), deleted)
	require.Equal(t, 0, repo.callCount)
}

type panickingUsageMetadataCleanupRepo struct {
	UsageCleanupRepository
}

func (p *panickingUsageMetadataCleanupRepo) DeleteExpiredUsageRequestMetadataBatch(_ context.Context, _ time.Time, _ int) (int64, error) {
	panic("simulated metadata cleanup panic")
}

func TestUsageCleanupService_RunMetadataRetentionPass_RecoversPanic(t *testing.T) {
	svc := &UsageCleanupService{
		repo: &panickingUsageMetadataCleanupRepo{},
	}
	require.NotPanics(t, func() {
		svc.runMetadataRetentionPass(context.Background())
	})
}

type stubUsageLogRepoWithMetadata struct {
	UsageLogRepository
	logs    []UsageLog
	metaMap map[int64]*UsageRequestMetadata
	metaErr error
	queried []int64
}

func (s *stubUsageLogRepoWithMetadata) ListWithFilters(_ context.Context, _ pagination.PaginationParams, _ usagestats.UsageLogFilters) ([]UsageLog, *pagination.PaginationResult, error) {
	out := make([]UsageLog, len(s.logs))
	copy(out, s.logs)
	return out, &pagination.PaginationResult{Total: int64(len(out))}, nil
}

func (s *stubUsageLogRepoWithMetadata) GetRequestMetadataByUsageLogIDs(_ context.Context, usageLogIDs []int64) (map[int64]*UsageRequestMetadata, error) {
	s.queried = append([]int64(nil), usageLogIDs...)
	if s.metaErr != nil {
		return nil, s.metaErr
	}
	return s.metaMap, nil
}

func TestUsageService_ListWithFilters_AttachesRequestMetadata(t *testing.T) {
	repo := &stubUsageLogRepoWithMetadata{
		logs: []UsageLog{
			{ID: 101, RequestID: "req-101"},
			{ID: 102, RequestID: "req-102"},
		},
		metaMap: map[int64]*UsageRequestMetadata{
			101: {
				UsageLogID:    101,
				RequestID:     "req-101",
				IsCompact:     true,
				CompactMode:   CompactModeEndpoint,
				PromptPreview: "compact me",
			},
		},
	}
	svc := NewUsageService(repo, nil, nil, nil)

	logs, res, err := svc.ListWithFilters(context.Background(), pagination.PaginationParams{Page: 1, PageSize: 20}, usagestats.UsageLogFilters{})
	require.NoError(t, err)
	require.NotNil(t, res)
	require.Len(t, logs, 2)
	require.Equal(t, []int64{101, 102}, repo.queried)
	require.NotNil(t, logs[0].RequestMetadata)
	require.True(t, logs[0].RequestMetadata.IsCompact)
	require.Equal(t, CompactModeEndpoint, logs[0].RequestMetadata.CompactMode)
	require.Nil(t, logs[1].RequestMetadata)
}

func TestUsageService_ListWithFilters_MetadataErrorGracefulFallback(t *testing.T) {
	repo := &stubUsageLogRepoWithMetadata{
		logs:    []UsageLog{{ID: 201, RequestID: "req-201"}},
		metaErr: errors.New("temporary metadata read failure"),
	}
	svc := NewUsageService(repo, nil, nil, nil)

	logs, _, err := svc.ListWithFilters(context.Background(), pagination.PaginationParams{Page: 1, PageSize: 20}, usagestats.UsageLogFilters{})
	require.NoError(t, err)
	require.Len(t, logs, 1)
	require.Nil(t, logs[0].RequestMetadata)
}
