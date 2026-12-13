package admin

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GetModelErrorSummary 按模型汇总上游错误（周期明细页「按模型汇总」视图）。
//
//	GET /api/v1/admin/ops/model-error-summary?since=&until=&platform=&group_id=
//
// since / until 为 RFC3339，缺省为最近 24h，跨度超过 7d 时截到 until 往前 7d。
func (h *OpsHandler) GetModelErrorSummary(c *gin.Context) {
	if h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Ops service not available")
		return
	}
	f, err := parseOpsModelErrorSummaryFilter(c)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	result, err := h.opsService.GetModelErrorSummary(c.Request.Context(), f)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func parseOpsModelErrorSummaryFilter(c *gin.Context) (service.OpsModelErrorSummaryFilter, error) {
	f := service.OpsModelErrorSummaryFilter{Platform: strings.TrimSpace(c.Query("platform"))}
	for _, p := range []struct {
		name   string
		target *time.Time
	}{{"since", &f.Since}, {"until", &f.Until}} {
		raw := strings.TrimSpace(c.Query(p.name))
		if raw == "" {
			continue
		}
		v, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return f, opsFilterParamError("Invalid " + p.name)
		}
		*p.target = v
	}
	if raw := strings.TrimSpace(c.Query("group_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			return f, opsFilterParamError("Invalid group_id")
		}
		f.GroupID = &id
	}
	return f, nil
}
