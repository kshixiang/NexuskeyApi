package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResponsesToChatPreservesCacheWriteUsage(t *testing.T) {
	timeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = timeout })

	response := `{"model":"gpt-test","usage":{"input_tokens":100,"output_tokens":5,"total_tokens":105,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30}}}`
	stream := "data: {\"type\":\"response.completed\",\"response\":" + response + "}\n\ndata: [DONE]\n\n"
	for _, tc := range []struct {
		name       string
		body       string
		format     types.RelayFormat
		usageField string
		handler    func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
	}{
		{"openai", response, types.RelayFormatOpenAI, `"cached_creation_tokens":30`, OaiResponsesToChatHandler},
		{"openai-stream", stream, types.RelayFormatOpenAI, `"cached_creation_tokens":30`, OaiResponsesToChatStreamHandler},
		{"gemini", response, types.RelayFormatGemini, `"totalTokenCount":105`, OaiResponsesToChatHandler},
		{"gemini-stream", stream, types.RelayFormatGemini, `"totalTokenCount":105`, OaiResponsesToChatStreamHandler},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{
				ChannelMeta:        &relaycommon.ChannelMeta{},
				RelayFormat:        tc.format,
				ShouldIncludeUsage: true,
			}
			resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.body))}
			usage, err := tc.handler(ctx, info, resp)
			require.Nil(t, err)
			require.NotNil(t, usage)
			require.Contains(t, recorder.Body.String(), tc.usageField)
			params := service.BuildTieredTokenParams(usage, false, map[string]bool{"cr": true, "cc": true})
			require.Equal(t, 50.0, params.P)
			require.Equal(t, 100.0, params.Len)
			require.Equal(t, 20.0, params.CR)
			require.Equal(t, 30.0, params.CC)
		})
	}
}
