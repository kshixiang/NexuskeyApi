package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/tidwall/gjson"
)

const chanshuiBaseURL = "https://chanshui.dev"

var chanshuiSections = map[string]bool{
	"fingerprint": true, "injection": true, "cache": true, "tools": true,
	"web": true, "knowledge": true, "token_inflation": true,
	"thinking": true, "deepseek_official": true, "kimi_kvv": true,
	"iq": true, "vision": true,
}

// ChanshuiRateLimitError carries the upstream Retry-After value so the
// controller can return a real HTTP 429 with the header.
type ChanshuiRateLimitError struct {
	RetryAfter int
}

func (e *ChanshuiRateLimitError) Error() string {
	return fmt.Sprintf("检测频率超限，请 %d 秒后重试", e.RetryAfter)
}

func IsChanshuiRateLimitError(err error) (int, bool) {
	var target *ChanshuiRateLimitError
	if errors.As(err, &target) {
		return target.RetryAfter, true
	}
	return 0, false
}

// firstEnabledKey returns the first enabled key of a channel without
// advancing its multi-key polling index.
func firstEnabledKey(channel *model.Channel) (string, error) {
	keys := channel.GetKeys()
	for i, key := range keys {
		if strings.TrimSpace(key) == "" {
			continue
		}
		if !channel.ChannelInfo.IsMultiKey {
			return key, nil
		}
		if channel.ChannelInfo.MultiKeyStatusList != nil {
			if status, ok := channel.ChannelInfo.MultiKeyStatusList[i]; ok && status != common.ChannelStatusEnabled {
				continue
			}
		}
		return key, nil
	}
	return "", errors.New("渠道没有可用的密钥")
}

type chanshuiStartRequest struct {
	BaseURL  string   `json:"base_url"`
	APIKey   string   `json:"api_key"`
	Model    string   `json:"model"`
	Protocol string   `json:"protocol,omitempty"`
	Timeout  int      `json:"timeout,omitempty"`
	Sections []string `json:"sections,omitempty"`
}

type chanshuiStartResponse struct {
	ID        string   `json:"id"`
	Status    string   `json:"status"`
	Sections  []string `json:"sections"`
	PollURL   string   `json:"poll_url"`
	ExpiresAt int64    `json:"expires_at"`
}

func parseRetryAfter(header string) int {
	if v, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && v > 0 {
		return v
	}
	return 60
}

// StartAudit submits an audit to chanshui.dev and stores a local record.
func StartAudit(ctx context.Context, channelID int, modelName string, sections []string, protocol string, timeout int) (*model.ChanshuiAudit, error) {
	channel, err := model.GetChannelById(channelID, true)
	if err != nil {
		return nil, errors.New("渠道不存在")
	}
	if channel.BaseURL == nil || strings.TrimSpace(*channel.BaseURL) == "" {
		return nil, errors.New("渠道未配置上游地址")
	}
	apiKey, err := firstEnabledKey(channel)
	if err != nil {
		return nil, err
	}
	modelName = strings.TrimSpace(modelName)
	if modelName == "" {
		return nil, errors.New("模型名不能为空")
	}
	if protocol == "" {
		protocol = "auto"
	}
	if protocol != "auto" && protocol != "chat" && protocol != "anthropic" && protocol != "openai" {
		return nil, errors.New("不支持的协议")
	}
	if timeout < 10 || timeout > 600 {
		timeout = 360
	}
	if len(sections) == 1 && sections[0] == "all" {
		sections = nil
	}
	if len(sections) > 0 {
		for _, s := range sections {
			if !chanshuiSections[s] {
				return nil, fmt.Errorf("不支持的检测板块: %s", s)
			}
		}
	}

	body := chanshuiStartRequest{
		BaseURL:  strings.TrimSpace(*channel.BaseURL),
		APIKey:   apiKey,
		Model:    modelName,
		Protocol: protocol,
		Timeout:  timeout,
		Sections: sections,
	}
	raw, err := common.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chanshuiBaseURL+"/api/v1/audits", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	client := GetHttpClient()
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法连接检测服务: %w", err)
	}
	defer res.Body.Close()
	resBody, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusAccepted {
		if res.StatusCode == http.StatusTooManyRequests {
			return nil, &ChanshuiRateLimitError{RetryAfter: parseRetryAfter(res.Header.Get("Retry-After"))}
		}
		msg := gjson.GetBytes(resBody, "message").String()
		if msg == "" {
			msg = gjson.GetBytes(resBody, "error").String()
		}
		if msg == "" {
			msg = fmt.Sprintf("检测服务返回 HTTP %d", res.StatusCode)
		}
		// An upstream may echo request fields in its error message; never let
		// the channel key leave the server.
		msg = strings.ReplaceAll(msg, apiKey, "***")
		return nil, errors.New(msg)
	}

	var upstream chanshuiStartResponse
	if err := common.Unmarshal(resBody, &upstream); err != nil {
		return nil, err
	}
	if upstream.ID == "" {
		return nil, errors.New("检测服务未返回检测编号")
	}
	sectionsJSON, _ := common.Marshal(body.Sections)
	record := &model.ChanshuiAudit{
		ChannelId: channelID,
		Model:     modelName,
		Protocol:  protocol,
		Sections:  string(sectionsJSON),
		RemoteId:  upstream.ID,
		PollUrl:   upstream.PollURL,
		Status:    upstream.Status,
		ExpiresAt: upstream.ExpiresAt,
		Groups:    strings.Split(channel.Group, ","),
	}
	if record.Status == "" {
		record.Status = "queued"
	}
	if err := model.InsertChanshuiAudit(record); err != nil {
		return nil, err
	}
	// Keep polling in the background so the audit converges even when the
	// admin closes the dialog (the dialog's timer is only for live feedback).
	go pollChanshuiInBackground(record.Id)
	return record, nil
}

// pollChanshuiInBackground drives an audit to a terminal state independently
// of any open browser dialog. It stops on terminal status or after a hard
// cap so a stuck upstream cannot spin forever.
func pollChanshuiInBackground(recordID int) {
	deadline := time.Now().Add(15 * time.Minute)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		record, err := PollAudit(context.Background(), recordID)
		if err == nil && record != nil {
			switch record.Status {
			case "done", "partial", "cancelled", "expired", "failed":
				return
			}
		}
		if time.Now().After(deadline) {
			return
		}
		<-ticker.C
	}
}

var chanshuiPollFailures sync.Map

// PollAudit refreshes one local audit record from the upstream poll URL.
func PollAudit(ctx context.Context, recordID int) (*model.ChanshuiAudit, error) {
	record, err := model.GetChanshuiAudit(recordID)
	if err != nil {
		return nil, err
	}
	switch record.Status {
	case "done", "partial", "cancelled", "expired", "failed":
		return record, nil
	}
	// Converge on expiry even when the upstream keeps returning "running".
	if record.ExpiresAt > 0 && common.GetTimestamp() > record.ExpiresAt {
		record.Status = "expired"
		record.FinishedAt = common.GetTimestamp()
		record.ErrorMessage = "检测结果已过期"
		chanshuiPollFailures.Delete(recordID)
		return record, model.UpdateChanshuiAudit(record)
	}
	if record.PollUrl == "" {
		return nil, errors.New("检测记录缺少轮询地址")
	}
	// PollUrl comes from the upstream response. Validate it as a same-origin
	// absolute path before joining it: an attacker-controlled value like
	// "@evil.com/x" would otherwise turn the concatenated URL into a request
	// to evil.com (SSRF).
	pollPath, err := url.Parse(record.PollUrl)
	if err != nil || pollPath.IsAbs() || pollPath.Host != "" || pollPath.User != nil ||
		pollPath.Scheme != "" || pollPath.Opaque != "" || !strings.HasPrefix(record.PollUrl, "/") ||
		strings.HasPrefix(record.PollUrl, "//") {
		return nil, errors.New("检测记录轮询地址无效")
	}
	if strings.ContainsAny(record.PollUrl, "\\@?#") {
		return nil, errors.New("检测记录轮询地址无效")
	}
	url := chanshuiBaseURL + record.PollUrl
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := GetHttpClient().Do(req)
	if err != nil {
		return markPollFailure(record, "无法连接检测服务")
	}
	defer res.Body.Close()
	resBody, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone {
		record.Status = "expired"
		record.FinishedAt = common.GetTimestamp()
		record.ErrorMessage = "检测结果已过期"
		chanshuiPollFailures.Delete(recordID)
		return record, model.UpdateChanshuiAudit(record)
	}
	if res.StatusCode != http.StatusOK {
		return markPollFailure(record, fmt.Sprintf("检测服务返回 HTTP %d", res.StatusCode))
	}

	status := gjson.GetBytes(resBody, "status").String()
	if status == "" {
		return markPollFailure(record, "检测服务返回无效状态")
	}
	// Any successful poll resets the consecutive-failure streak; otherwise
	// "fail, succeed, fail" would wrongly reach the 3-failure terminal state.
	chanshuiPollFailures.Delete(recordID)
	if status != "queued" && status != "running" && status != "done" &&
		status != "partial" && status != "cancelled" {
		return markPollFailure(record, "检测服务返回未知状态")
	}
	record.Status = status
	if status == "done" || status == "partial" {
		verdict := gjson.GetBytes(resBody, "verdict").Raw
		probes := gjson.GetBytes(resBody, "probes").Raw
		if verdict == "" {
			verdict = "{}"
		}
		if probes == "" {
			probes = "[]"
		}
		record.Verdict = verdict
		record.Probes = probes
		record.TotalScore = extractTotalScore(verdict)
	}
	if status == "cancelled" || status == "done" || status == "partial" {
		record.FinishedAt = common.GetTimestamp()
	}
	if expires := gjson.GetBytes(resBody, "expires_at").Int(); expires > 0 {
		record.ExpiresAt = expires
	}
	return record, model.UpdateChanshuiAudit(record)
}

func markPollFailure(record *model.ChanshuiAudit, msg string) (*model.ChanshuiAudit, error) {
	counter, _ := chanshuiPollFailures.LoadOrStore(record.Id, new(atomic.Int64))
	failures := counter.(*atomic.Int64).Add(1)
	if failures >= 3 {
		record.Status = "failed"
		record.ErrorMessage = msg
		record.FinishedAt = common.GetTimestamp()
		chanshuiPollFailures.Delete(record.Id)
	}
	return record, model.UpdateChanshuiAudit(record)
}

func extractTotalScore(verdictRaw string) float64 {
	for _, path := range []string{"total.score", "total.total", "total.value", "score"} {
		result := gjson.Get(verdictRaw, path)
		if result.Exists() && result.Type == gjson.Number {
			return result.Float()
		}
	}
	return 0
}

// ResumePendingChanshuiAudits restarts background polling for audits that were
// still running before a restart. Called once at startup.
func ResumePendingChanshuiAudits() {
	ids, err := model.ListPendingChanshuiAuditIDs()
	if err != nil {
		return
	}
	for _, id := range ids {
		go pollChanshuiInBackground(id)
	}
}

func ListAudits(channelID, limit int) ([]model.ChanshuiAudit, error) {
	return model.ListChanshuiAuditsByChannel(channelID, limit)
}

func ListGroupScores(group, modelName string, limit int) ([]model.ChanshuiGroupScore, error) {
	return model.ListChanshuiGroupScores(group, modelName, limit)
}

// ListModelCards returns aggregated quality-test cards for every audited
// (group, model) pair, newest audit first.
func ListModelCards() ([]model.ChanshuiModelCard, error) {
	return model.ListChanshuiModelCards()
}
