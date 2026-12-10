package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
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

func TestResponsesToChatStreamsToolCallAfterText(t *testing.T) {
	output, relayErr := recordResponsesAsChat(t, `
data: {"type":"response.output_text.delta","delta":"Let me check."}

data: {"type":"response.output_item.added","item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":""}}

data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"id\":"}

data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"42}"}

data: {"type":"response.output_item.done","item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{\"id\":42}"}}

data: {"type":"response.completed","response":{"status":"completed"}}

`)
	require.Nil(t, relayErr)
	var content, arguments strings.Builder
	var toolNames, finishReasons []string
	for _, line := range strings.Split(output, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var chunk dto.ChatCompletionsStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(data, &chunk))
		for _, choice := range chunk.Choices {
			content.WriteString(choice.Delta.GetContentString())
			for _, tool := range choice.Delta.ToolCalls {
				require.Equal(t, "Let me check.", content.String())
				require.Equal(t, "call_1", tool.ID)
				require.NotNil(t, tool.Index)
				require.Zero(t, *tool.Index)
				if tool.Function.Name != "" {
					toolNames = append(toolNames, tool.Function.Name)
				}
				arguments.WriteString(tool.Function.Arguments)
			}
			if choice.FinishReason != nil {
				finishReasons = append(finishReasons, *choice.FinishReason)
			}
		}
	}
	require.Equal(t, "Let me check.", content.String())
	require.Equal(t, []string{"lookup"}, toolNames)
	require.Equal(t, `{"id":42}`, arguments.String())
	require.Equal(t, []string{"tool_calls"}, finishReasons)
	require.True(t, strings.HasSuffix(output, "data: [DONE]\n\n"))
}

func TestResponsesToChatStreamsIncompleteFinishReason(t *testing.T) {
	for _, tc := range []struct {
		reason string
		finish string
	}{
		{reason: "max_output_tokens", finish: "length"},
		{reason: "content_filter", finish: "content_filter"},
		{reason: "unrecognized_reason"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			output, relayErr := recordResponsesAsChat(t, `
data: {"type":"response.output_text.delta","delta":"Partial answer"}

data: {"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"`+tc.reason+`"},"usage":{"input_tokens":10,"output_tokens":3,"total_tokens":13}}}

`)
			require.Contains(t, output, `"content":"Partial answer"`)
			if tc.finish == "" {
				require.NotNil(t, relayErr)
				require.NotContains(t, output, "data: [DONE]")
			} else {
				require.Nil(t, relayErr)
				require.Contains(t, output, `"finish_reason":"`+tc.finish+`"`)
				require.Contains(t, output, `"total_tokens":13`)
				require.True(t, strings.HasSuffix(output, "data: [DONE]\n\n"))
			}
			require.NotContains(t, output, `"finish_reason":"stop"`)
		})
	}
}

func recordResponsesAsChat(t *testing.T, stream string) (string, *types.NewAPIError) {
	t.Helper()
	timeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = timeout })

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		ChannelMeta:        &relaycommon.ChannelMeta{UpstreamModelName: "gpt-test"},
		RelayFormat:        types.RelayFormatOpenAI,
		ShouldIncludeUsage: true,
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(stream)),
	}
	_, relayErr := OaiResponsesToChatStreamHandler(ctx, info, resp)
	return recorder.Body.String(), relayErr
}
