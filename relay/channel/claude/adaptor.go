package claude

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"

	"github.com/gin-gonic/gin"
)

type Adaptor struct {
}

// NormalizeClaudeMediaURLs converts native Claude image and document URL
// sources to inline base64 while preserving all unrelated request fields.
func (a *Adaptor) NormalizeClaudeMediaURLs(c *gin.Context, body []byte) ([]byte, error) {
	normalized, changed, err := normalizeClaudeJSONValue(c, common.RawMessage(body))
	if err != nil {
		return nil, err
	}
	if !changed {
		return body, nil
	}
	return normalized, nil
}

func normalizeClaudeJSONValue(c *gin.Context, value common.RawMessage) (common.RawMessage, bool, error) {
	switch common.GetJsonType(value) {
	case "object":
		var object map[string]common.RawMessage
		if err := common.Unmarshal(value, &object); err != nil {
			return nil, false, err
		}

		changed := false
		if mediaType, ok := claudeJSONType(object["type"]); ok && (mediaType == "image" || mediaType == "document") {
			if source, ok := claudeJSONObject(object["source"]); ok {
				if sourceType, ok := claudeJSONType(source["type"]); ok && sourceType == "url" {
					var url string
					if err := common.Unmarshal(source["url"], &url); err != nil || url == "" {
						if err != nil {
							return nil, false, fmt.Errorf("decode Claude media URL: %w", err)
						}
						return nil, false, errors.New("Claude media URL is empty")
					}
					base64Data, mimeType, err := service.GetBase64Data(c, types.NewURLFileSource(url), "formatting media for Claude")
					if err != nil {
						return nil, false, fmt.Errorf("get file base64 from url failed: %w", err)
					}
					source["type"], _ = common.Marshal("base64")
					source["media_type"], _ = common.Marshal(mimeType)
					source["data"], _ = common.Marshal(base64Data)
					delete(source, "url")
					updatedSource, err := common.Marshal(source)
					if err != nil {
						return nil, false, err
					}
					object["source"] = updatedSource
					changed = true
				}
			}
		}

		for key, child := range object {
			if key == "source" && changed {
				continue
			}
			updated, childChanged, err := normalizeClaudeJSONValue(c, child)
			if err != nil {
				return nil, false, err
			}
			if childChanged {
				object[key] = updated
				changed = true
			}
		}
		if !changed {
			return value, false, nil
		}
		updated, err := common.Marshal(object)
		return updated, true, err

	case "array":
		var array []common.RawMessage
		if err := common.Unmarshal(value, &array); err != nil {
			return nil, false, err
		}
		changed := false
		for i, child := range array {
			updated, childChanged, err := normalizeClaudeJSONValue(c, child)
			if err != nil {
				return nil, false, err
			}
			if childChanged {
				array[i] = updated
				changed = true
			}
		}
		if !changed {
			return value, false, nil
		}
		updated, err := common.Marshal(array)
		return updated, true, err
	default:
		return value, false, nil
	}
}

func claudeJSONObject(value common.RawMessage) (map[string]common.RawMessage, bool) {
	if common.GetJsonType(value) != "object" {
		return nil, false
	}
	var object map[string]common.RawMessage
	if err := common.Unmarshal(value, &object); err != nil {
		return nil, false
	}
	return object, true
}

func claudeJSONType(value common.RawMessage) (string, bool) {
	if common.GetJsonType(value) != "string" {
		return "", false
	}
	var result string
	if err := common.Unmarshal(value, &result); err != nil {
		return "", false
	}
	return result, true
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	result, err := service.ConvertRequest(c, info, types.RelayFormatClaude, request)
	if err != nil {
		return nil, err
	}
	return result.Value, nil
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	if request.MaxTokens != nil && *request.MaxTokens == 0 {
		request.MaxTokens = nil
	}
	if err := relayconvert.ApplyClaudeThinkingModel(request, info); err != nil {
		return nil, err
	}
	// A model reasoning suffix replaces the client's thinking config, but
	// block_binding is a conversation control, not a reasoning setting. Keep
	// the client's value when the rendered mode is still adaptive.
	if original, ok := info.Request.(*dto.ClaudeRequest); ok && original.Thinking != nil &&
		request.Thinking != nil && request.Thinking.Type == "adaptive" && len(request.Thinking.BlockBinding) == 0 {
		request.Thinking.BlockBinding = original.Thinking.BlockBinding
	}
	if request.MaxTokens == nil {
		defaultMaxTokens := uint(model_setting.GetClaudeSettings().GetDefaultMaxTokens(request.Model))
		request.MaxTokens = &defaultMaxTokens
	}
	// ApplyClaudeThinkingModel no longer rewrites request.Model. Do not write
	// a still-suffixed name back over the entry-normalized UpstreamModelName
	// (AWS/Vertex look up getAwsModelID / claudeModelMap from that field).
	if info.UpstreamModelName == "" {
		info.UpstreamModelName = request.Model
	}
	return request, nil
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	//TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	//TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	requestURL := fmt.Sprintf("%s/v1/messages", info.ChannelBaseUrl)
	if !shouldAppendClaudeBetaQuery(info) {
		return requestURL, nil
	}

	parsedURL, err := url.Parse(requestURL)
	if err != nil {
		return "", err
	}
	query := parsedURL.Query()
	query.Set("beta", "true")
	parsedURL.RawQuery = query.Encode()
	return parsedURL.String(), nil
}

func shouldAppendClaudeBetaQuery(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	if info.IsClaudeBetaQuery {
		return true
	}
	if info.ChannelOtherSettings.ClaudeBetaQuery {
		return true
	}
	return false
}

func CommonClaudeHeadersOperation(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) {
	// common headers operation
	// A client may send several anthropic-beta lines; the API reads one
	// comma-separated list, so forward all of them.
	anthropicBeta := strings.Join(c.Request.Header.Values("anthropic-beta"), ",")
	if anthropicBeta != "" {
		req.Set("anthropic-beta", anthropicBeta)
	}
	model_setting.GetClaudeSettings().WriteHeaders(info.OriginModelName, req)
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	req.Set("x-api-key", info.ApiKey)
	anthropicVersion := c.Request.Header.Get("anthropic-version")
	if anthropicVersion == "" {
		anthropicVersion = "2023-06-01"
	}
	req.Set("anthropic-version", anthropicVersion)
	CommonClaudeHeadersOperation(c, req, info)
	return nil
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	result, err := service.ConvertRequest(c, info, types.RelayFormatClaude, request)
	if err != nil {
		return nil, err
	}
	return result.Value, nil
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, nil
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	//TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	result, err := service.ConvertRequest(c, info, types.RelayFormatClaude, &request)
	if err != nil {
		return nil, err
	}
	claudeRequest, ok := result.Value.(*dto.ClaudeRequest)
	if !ok {
		return nil, fmt.Errorf("expected Anthropic Messages request, got %T", result.Value)
	}
	return claudeRequest, nil
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoApiRequest(a, c, info, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	info.FinalRequestRelayFormat = types.RelayFormatClaude
	if info.RelayFormat == types.RelayFormatOpenAIResponses && info.IsStream {
		return ClaudeResponsesStreamHandler(c, resp, info)
	}
	if info.IsStream {
		return ClaudeStreamHandler(c, resp, info)
	} else {
		return ClaudeHandler(c, resp, info)
	}
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}
