//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type grokObservationRepoStub struct {
	mu          sync.Mutex
	batches     [][]GrokQuotaObservation
	insertErr   error
	listFilter  GrokQuotaObservationFilter
	listRows    []GrokQuotaObservation
	cutoff      time.Time
	deleteBatch int
}

var _ GrokQuotaObservationRepository = (*grokObservationRepoStub)(nil)

func (s *grokObservationRepoStub) InsertGrokQuotaObservations(_ context.Context, rows []GrokQuotaObservation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, append([]GrokQuotaObservation(nil), rows...))
	return s.insertErr
}

func (s *grokObservationRepoStub) ListGrokQuotaObservations(_ context.Context, f GrokQuotaObservationFilter) ([]GrokQuotaObservation, error) {
	s.listFilter = f
	return s.listRows, nil
}

func (s *grokObservationRepoStub) DeleteGrokQuotaObservationsBefore(_ context.Context, cutoff time.Time, batchSize int) (int64, error) {
	s.cutoff, s.deleteBatch = cutoff, batchSize
	return 3, nil
}

func (s *grokObservationRepoStub) rowCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, b := range s.batches {
		n += len(b)
	}
	return n
}

func grokErrorObs(accountID int64) GrokQuotaObservation {
	return GrokQuotaObservation{AccountID: accountID, StatusCode: http.StatusTooManyRequests, Source: GrokQuotaObservationSourceError, ObservedAt: time.Now()}
}

func TestGrokQuotaObserver_EnqueueNeverBlocksWhenFull(t *testing.T) {
	o := NewGrokQuotaObserver(&grokObservationRepoStub{}) // 未 Start：没有消费者
	done := make(chan struct{})
	go func() {
		for i := 0; i < grokObservationQueueSize+25; i++ {
			o.enqueue(grokErrorObs(int64(i + 1)))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("enqueue blocked on a full queue")
	}
	require.Equal(t, int64(25), o.dropped.Load())
}

func TestGrokQuotaObserver_NilSafe(t *testing.T) {
	var o *GrokQuotaObserver
	require.NotPanics(t, func() {
		o.observe(grokQuotaObservationInput{Account: &Account{ID: 1}})
		o.Start()
		o.Stop()
	})
	_, err := o.List(context.Background(), GrokQuotaObservationFilter{})
	require.Error(t, err)

	var gw *OpenAIGatewayService
	require.NotPanics(t, func() { gw.observeGrokQuota(context.Background(), grokQuotaObservationInput{}) })
	require.NotPanics(t, func() {
		(&OpenAIGatewayService{}).observeGrokQuota(context.Background(), grokQuotaObservationInput{Account: &Account{ID: 1}})
	})
}

func TestGrokQuotaObserver_FlushesFullBatchAndOnStop(t *testing.T) {
	repo := &grokObservationRepoStub{}
	o := NewGrokQuotaObserver(repo)
	o.flushInterval = time.Hour // 只靠「满批」与 Stop 触发写入
	o.Start()

	for i := 0; i < grokObservationBatchSize; i++ {
		o.enqueue(grokErrorObs(int64(i + 1)))
	}
	require.Eventually(t, func() bool { return repo.rowCount() == grokObservationBatchSize }, 2*time.Second, 10*time.Millisecond)

	for i := 0; i < 7; i++ {
		o.enqueue(grokErrorObs(int64(i + 1)))
	}
	o.Stop()
	require.Equal(t, grokObservationBatchSize+7, repo.rowCount(), "Stop drains and flushes the tail")
}

func TestGrokQuotaObserver_SamplesBeforeWriting(t *testing.T) {
	repo := &grokObservationRepoStub{}
	o := NewGrokQuotaObserver(repo)
	o.flushInterval = time.Hour
	o.Start()
	now := time.Now()
	for i := 0; i < 50; i++ {
		o.enqueue(grokSampleObs(now.Add(time.Duration(i)*time.Millisecond), 8000, 50_000_000))
	}
	o.Stop()
	require.Equal(t, 1, repo.rowCount(), "unchanged 2xx snapshots collapse to one row")
}

func TestGrokQuotaObserver_InsertFailureIsSwallowed(t *testing.T) {
	repo := &grokObservationRepoStub{insertErr: errors.New("db down")}
	o := NewGrokQuotaObserver(repo)
	batch := o.flush([]GrokQuotaObservation{grokErrorObs(1)})
	require.Empty(t, batch)
	require.Equal(t, 1, repo.rowCount())
}

func TestGrokQuotaObserver_CleanupUsesRetentionCutoff(t *testing.T) {
	repo := &grokObservationRepoStub{}
	o := NewGrokQuotaObserver(repo)
	now := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	o.runCleanupPass(now)
	require.Equal(t, now.Add(-30*24*time.Hour), repo.cutoff)
	require.Equal(t, grokObservationCleanupBatchSize, repo.deleteBatch)
}

func TestGrokQuotaObserver_ListClampsAndValidates(t *testing.T) {
	repo := &grokObservationRepoStub{}
	o := NewGrokQuotaObserver(repo)
	ctx := context.Background()

	rows, err := o.List(ctx, GrokQuotaObservationFilter{})
	require.NoError(t, err)
	require.NotNil(t, rows)
	require.Equal(t, GrokQuotaObservationDefaultLimit, repo.listFilter.Limit)

	_, err = o.List(ctx, GrokQuotaObservationFilter{Limit: 999999})
	require.NoError(t, err)
	require.Equal(t, GrokQuotaObservationMaxLimit, repo.listFilter.Limit)

	since := time.Now()
	until := since.Add(-time.Hour)
	_, err = o.List(ctx, GrokQuotaObservationFilter{Since: &since, Until: &until})
	require.Error(t, err)
}

func TestOpenAIGatewayService_GrokResponseHeadersAreObserved(t *testing.T) {
	o := NewGrokQuotaObserver(&grokObservationRepoStub{}) // 不 Start，直接读队列
	svc := &OpenAIGatewayService{}
	svc.SetGrokQuotaObserver(o)
	headers := http.Header{}
	headers.Set("x-ratelimit-limit-requests", "8300")
	headers.Set("x-ratelimit-remaining-requests", "8299")

	ctx := withGrokTeamRateLimitModel(context.Background(), "grok-4.7")
	svc.updateGrokUsageFromResponse(ctx, &Account{ID: 11}, headers, http.StatusOK)
	svc.updateGrokUsageFromResponse(ctx, &Account{ID: 11}, http.Header{}, http.StatusOK) // 无额度头：不记录

	require.Len(t, o.queue, 1)
	obs := <-o.queue
	require.Equal(t, int64(11), obs.AccountID)
	require.Equal(t, GrokQuotaObservationSourceResponse, obs.Source)
	require.Equal(t, int64(8299), *obs.RequestsRemaining)
	require.Equal(t, "8300", obs.Headers["x-ratelimit-limit-requests"])
}
