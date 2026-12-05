package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

func StartChanshuiAudit(c *gin.Context) {
	var input struct {
		ChannelID int      `json:"channel_id"`
		Model     string   `json:"model"`
		Sections  []string `json:"sections"`
		Protocol  string   `json:"protocol"`
		Timeout   int      `json:"timeout"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := common.DecodeJson(c.Request.Body, &input); err != nil {
		common.ApiError(c, err)
		return
	}
	if input.ChannelID <= 0 {
		common.ApiErrorMsg(c, "Invalid channel ID")
		return
	}
	record, err := service.StartAudit(c.Request.Context(), input.ChannelID, input.Model, input.Sections, input.Protocol, input.Timeout)
	if err != nil {
		if retryAfter, ok := service.IsChanshuiRateLimitError(err); ok {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
			c.JSON(http.StatusTooManyRequests, gin.H{
				"success":     false,
				"message":     err.Error(),
				"retry_after": retryAfter,
			})
			return
		}
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, record)
}

func GetChanshuiAudit(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	if id <= 0 {
		common.ApiErrorMsg(c, "Invalid ID")
		return
	}
	record, err := service.PollAudit(c.Request.Context(), id)
	chanshuiAuditResult(c, record, err)
}

func ListChanshuiAudits(c *gin.Context) {
	channelID, _ := strconv.Atoi(c.Query("channel_id"))
	if channelID <= 0 {
		common.ApiErrorMsg(c, "Invalid channel ID")
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	records, err := service.ListAudits(channelID, limit)
	chanshuiAuditResult(c, records, err)
}

// GetChanshuiModelScores is the read-only, login-gated endpoint used by the
// pricing model details page. It never returns channel identifiers.
func GetChanshuiModelScores(c *gin.Context) {
	group := c.Query("group")
	modelName := c.Query("model")
	if group == "" || modelName == "" {
		common.ApiErrorMsg(c, "group and model are required")
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	scores, err := service.ListGroupScores(group, modelName, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	currentScore := 0.0
	if len(scores) > 0 {
		currentScore = scores[0].Score
	}
	common.ApiSuccess(c, gin.H{
		"group":         group,
		"model":         modelName,
		"current_score": currentScore,
		"history":       scores,
	})
}

func chanshuiAuditResult(c *gin.Context, data any, err error) {
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, data)
}

// GetChanshuiModelCards returns one aggregated quality-test card per audited
// (group, model) pair. Login-gated like the scores endpoint; no channel ids.
func GetChanshuiModelCards(c *gin.Context) {
	cards, err := service.ListModelCards()
	chanshuiAuditResult(c, cards, err)
}
