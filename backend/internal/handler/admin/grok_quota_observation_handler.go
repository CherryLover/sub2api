package admin

import (
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

const grokQuotaObservationMaxModelLen = 128

// GrokQuotaObservationHandler Grok 额度观测流水只读接口。
type GrokQuotaObservationHandler struct {
	observer *service.GrokQuotaObserver
}

// NewGrokQuotaObservationHandler creates the Grok quota observation handler.
func NewGrokQuotaObservationHandler(observer *service.GrokQuotaObserver) *GrokQuotaObservationHandler {
	return &GrokQuotaObservationHandler{observer: observer}
}

// List 按 observed_at 倒序返回观测流水。
// GET /api/v1/admin/grok-quota-observations?account_id=&model=&since=&until=&limit=
// since/until 接受 RFC3339 或 Unix 秒；limit 默认 500，最大 5000。
func (h *GrokQuotaObservationHandler) List(c *gin.Context) {
	filter, ok := parseGrokQuotaObservationFilter(c)
	if !ok {
		return
	}
	rows, err := h.observer.List(c.Request.Context(), filter)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": rows, "count": len(rows), "limit": filter.Limit})
}

// parseGrokQuotaObservationFilter 解析并校验查询参数；失败时已写出 400。
func parseGrokQuotaObservationFilter(c *gin.Context) (service.GrokQuotaObservationFilter, bool) {
	var filter service.GrokQuotaObservationFilter
	var ok bool
	if filter.AccountID, ok = parseOptionalPositiveInt64Query(c, "account_id"); !ok {
		return filter, false
	}
	if filter.Model = strings.TrimSpace(c.Query("model")); len(filter.Model) > grokQuotaObservationMaxModelLen {
		response.BadRequest(c, "model is too long")
		return filter, false
	}
	if filter.Since, ok = parseOptionalTimeQuery(c, "since"); !ok {
		return filter, false
	}
	if filter.Until, ok = parseOptionalTimeQuery(c, "until"); !ok {
		return filter, false
	}
	filter.Limit, ok = parseBoundedIntQuery(c, "limit", service.GrokQuotaObservationDefaultLimit, 1, service.GrokQuotaObservationMaxLimit)
	return filter, ok
}

func parseOptionalPositiveInt64Query(c *gin.Context, name string) (int64, bool) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return 0, true
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		response.BadRequest(c, name+" must be a positive integer")
		return 0, false
	}
	return value, true
}

func parseOptionalTimeQuery(c *gin.Context, name string) (*time.Time, bool) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return nil, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return &t, true
	}
	if secs, err := strconv.ParseInt(raw, 10, 64); err == nil && secs > 0 {
		t := time.Unix(secs, 0).UTC()
		return &t, true
	}
	response.BadRequest(c, name+" must be RFC3339 or unix seconds")
	return nil, false
}
