package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// =============================================================================
// Gemini service_account（Vertex AI）上游模型同步
// -----------------------------------------------------------------------------
// 目录接口：GET /v1beta1/publishers/google/models
//   - 鉴权复用 GeminiTokenProvider 的 SA token 缓存（vertex_service_account.go）。
//   - 计费/配额归属通过 x-goog-user-project 指向账号 project_id。
//   - 不用 view=BASIC：实测该视图返回空列表。
//
// Host 选择：publisher 模型目录是全局资源，与账号 location 无关；区域 host
// 并不保证提供该目录，因此列表固定走全局 host。推理请求仍按 location 选 host
// （见 buildVertexGeminiURL），二者互不影响。
// =============================================================================

const (
	vertexPublisherModelsURL      = "https://aiplatform.googleapis.com/v1beta1/publishers/google/models"
	vertexPublisherModelsPageSize = "300"
	vertexPublisherModelsMaxPages = 10
)

// 目录混有 TTS / 转写 / 向量 / 实时音频等非对话模型，同步只为白名单提供对话候选。
var vertexNonChatModelMarkers = []string{"-tts", "transcribe", "embedding", "live"}

type vertexPublisherModelEntry struct {
	Name string `json:"name"`
}

type vertexPublisherModelsPage struct {
	PublisherModels []vertexPublisherModelEntry `json:"publisherModels"`
	NextPageToken   string                      `json:"nextPageToken"`
}

func (s *AccountTestService) fetchGeminiVertexUpstreamModels(ctx context.Context, account *Account) ([]string, error) {
	projectID := account.VertexProjectID()
	if projectID == "" {
		return nil, newUpstreamModelSyncConfigError("Vertex project_id is required for upstream model sync", nil)
	}
	accessToken, err := s.geminiUpstreamModelsAccessToken(ctx, account)
	if err != nil {
		return nil, err
	}

	models, err := s.collectVertexPublisherModelIDs(ctx, account, accessToken, projectID)
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, newUpstreamModelSyncUpstreamError("Upstream returned no supported models", nil)
	}
	return dedupeAndSortModelIDs(models), nil
}

// collectVertexPublisherModelIDs 逐页拉取目录，页数设上限以防上游分页失控。
func (s *AccountTestService) collectVertexPublisherModelIDs(ctx context.Context, account *Account, accessToken, projectID string) ([]string, error) {
	var models []string
	pageToken := ""
	for page := 0; page < vertexPublisherModelsMaxPages; page++ {
		req, err := buildVertexPublisherModelsRequest(ctx, accessToken, projectID, pageToken)
		if err != nil {
			return nil, err
		}
		body, err := s.readUpstreamModelsBody(req, account)
		if err != nil {
			return nil, err
		}
		pageModels, nextPageToken, err := parseVertexPublisherModelsPage(body)
		if err != nil {
			return nil, newUpstreamModelSyncUpstreamError("Upstream model list response was not valid JSON", err)
		}
		models = append(models, pageModels...)
		if nextPageToken == "" {
			break
		}
		pageToken = nextPageToken
	}
	return models, nil
}

func buildVertexPublisherModelsRequest(ctx context.Context, accessToken, projectID, pageToken string) (*http.Request, error) {
	query := url.Values{}
	query.Set("pageSize", vertexPublisherModelsPageSize)
	if pageToken != "" {
		query.Set("pageToken", pageToken)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, vertexPublisherModelsURL+"?"+query.Encode(), nil)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Vertex model list URL", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("x-goog-user-project", projectID)
	return req, nil
}

// parseVertexPublisherModelsPage 返回本页的对话模型 ID 与下一页 token。
func parseVertexPublisherModelsPage(body []byte) ([]string, string, error) {
	var page vertexPublisherModelsPage
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, "", fmt.Errorf("parse vertex publisher models: %w", err)
	}
	models := make([]string, 0, len(page.PublisherModels))
	for _, entry := range page.PublisherModels {
		if modelID := vertexPublisherModelID(entry.Name); isVertexGeminiChatModelID(modelID) {
			models = append(models, modelID)
		}
	}
	return models, strings.TrimSpace(page.NextPageToken), nil
}

// vertexPublisherModelID 取资源名最后一段：publishers/google/models/gemini-x → gemini-x。
func vertexPublisherModelID(name string) string {
	name = strings.TrimSpace(name)
	return name[strings.LastIndex(name, "/")+1:]
}

// isVertexGeminiChatModelID 只保留 gemini 开头且不带非对话标记的 ID。
// 结果仍只是候选：目录中部分模型在特定 location 的 generateContent 会 404。
func isVertexGeminiChatModelID(modelID string) bool {
	id := strings.ToLower(modelID)
	if !strings.HasPrefix(id, "gemini") {
		return false
	}
	for _, marker := range vertexNonChatModelMarkers {
		if strings.Contains(id, marker) {
			return false
		}
	}
	return true
}

// geminiUpstreamModelsAccessToken 经 GeminiTokenProvider 取 token：
// OAuth 走刷新逻辑，service_account 走 Vertex SA 换取与缓存。
func (s *AccountTestService) geminiUpstreamModelsAccessToken(ctx context.Context, account *Account) (string, error) {
	if s.geminiTokenProvider == nil {
		return "", newUpstreamModelSyncConfigError("Gemini token provider is not configured", nil)
	}
	accessToken, err := s.geminiTokenProvider.GetAccessToken(ctx, account)
	if err != nil {
		return "", newUpstreamModelSyncUpstreamError("Failed to get Gemini access token", err)
	}
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return "", newUpstreamModelSyncConfigError("No Gemini access token is available", nil)
	}
	return accessToken, nil
}
