//go:build unit

package service

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func grokTestInt64Ptr(v int64) *int64 { return &v }

func grokSampleObs(at time.Time, reqRemaining, tokRemaining int64) GrokQuotaObservation {
	return GrokQuotaObservation{
		AccountID: 1, Model: "grok-4.7", ObservedAt: at, StatusCode: http.StatusOK,
		Source:        GrokQuotaObservationSourceResponse,
		RequestsLimit: grokTestInt64Ptr(8300), RequestsRemaining: grokTestInt64Ptr(reqRemaining),
		TokensLimit: grokTestInt64Ptr(53_000_000), TokensRemaining: grokTestInt64Ptr(tokRemaining),
	}
}

func TestGrokObservationSampler_Decisions(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	first := grokSampleObs(base, 8000, 50_000_000)

	cases := []struct {
		name string
		next GrokQuotaObservation
		want bool
	}{
		{"tiny drop within interval is skipped", grokSampleObs(base.Add(5*time.Second), 7999, 49_999_000), false},
		{"interval elapsed", grokSampleObs(base.Add(30*time.Second), 8000, 50_000_000), true},
		{"requests drop >= 1% of limit", grokSampleObs(base.Add(time.Second), 8000-83, 50_000_000), true},
		{"tokens drop >= 1% of limit", grokSampleObs(base.Add(time.Second), 8000, 50_000_000-530_000), true},
		{"remaining went up (reset)", grokSampleObs(base.Add(time.Second), 8001, 50_000_000), true},
		{"other model is independent", func() GrokQuotaObservation {
			o := grokSampleObs(base.Add(time.Second), 8000, 50_000_000)
			o.Model = "grok-4.5"
			return o
		}(), true},
		{"limit changed", func() GrokQuotaObservation {
			o := grokSampleObs(base.Add(time.Second), 8000, 50_000_000)
			o.TokensLimit = grokTestInt64Ptr(2_000_000)
			return o
		}(), true},
		{"window disappeared", func() GrokQuotaObservation {
			o := grokSampleObs(base.Add(time.Second), 8000, 50_000_000)
			o.TokensRemaining = nil
			return o
		}(), true},
		{"error status always written", func() GrokQuotaObservation {
			o := grokSampleObs(base.Add(time.Second), 8000, 50_000_000)
			o.StatusCode = http.StatusTooManyRequests
			return o
		}(), true},
		{"error source always written", func() GrokQuotaObservation {
			o := grokSampleObs(base.Add(time.Second), 8000, 50_000_000)
			o.Source = GrokQuotaObservationSourceError
			return o
		}(), true},
		{"probe always written", func() GrokQuotaObservation {
			o := grokSampleObs(base.Add(time.Second), 8000, 50_000_000)
			o.Source = GrokQuotaObservationSourceProbe
			return o
		}(), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newGrokObservationSampler(grokObservationSampleInterval)
			require.True(t, s.admit(first), "first observation always written")
			require.Equal(t, tc.want, s.admit(tc.next))
		})
	}
}

func TestGrokObservationSampler_SlowDrainAccumulatesAgainstLastWrite(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	s := newGrokObservationSampler(grokObservationSampleInterval)
	require.True(t, s.admit(grokSampleObs(base, 8000, 50_000_000)))

	written := 0
	for i := int64(1); i <= 83; i++ {
		if s.admit(grokSampleObs(base.Add(time.Duration(i)*100*time.Millisecond), 8000-i, 50_000_000)) {
			written++
		}
	}
	require.Equal(t, 1, written, "only the 83rd single-request decrement crosses 1% of 8300")
}

func TestGrokObservationMeaningfulDelta(t *testing.T) {
	require.Equal(t, int64(1), grokObservationMeaningfulDelta(nil))
	require.Equal(t, int64(1), grokObservationMeaningfulDelta(grokTestInt64Ptr(50)))
	require.Equal(t, int64(83), grokObservationMeaningfulDelta(grokTestInt64Ptr(8300)))
}
