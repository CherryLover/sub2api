package admin

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

const (
	accountQuotaWindowHistoryDefaultLimit = 30
	accountQuotaWindowHistoryMaxLimit     = 100
)

// GetQuotaWindowHistory 查询账号 5h/7d 周期历史记录（含按模型拆分明细与满额折算估算）。
// GET /api/v1/admin/accounts/:id/quota-window-history?window_type=5h|7d&limit=30
func (h *AccountHandler) GetQuotaWindowHistory(c *gin.Context) {
	accountID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || accountID <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return
	}

	windowType, valid := service.NormalizeQuotaWindowType(c.Query("window_type"))
	if !valid {
		response.BadRequest(c, "window_type must be one of: 5h, 7d")
		return
	}

	limit, ok := parseBoundedIntQuery(c, "limit", accountQuotaWindowHistoryDefaultLimit, 1, accountQuotaWindowHistoryMaxLimit)
	if !ok {
		return
	}

	if h.accountUsageService == nil {
		response.InternalError(c, "account usage service unavailable")
		return
	}

	ctx := c.Request.Context()
	account, err := h.adminService.GetAccount(ctx, accountID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	result, err := h.accountUsageService.GetAccountQuotaWindowHistory(ctx, account, windowType, limit)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, result)
}
