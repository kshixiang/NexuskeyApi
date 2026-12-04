package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestUnconfirmUpstreamModelQuotesKeepsPublishedPricing(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(
		&model.User{}, &model.Model{}, &model.Vendor{}, &model.Channel{},
		&model.UpstreamQuoteChannel{}, &model.UpstreamQuoteGroup{}, &model.UpstreamQuoteModel{},
		&model.UpstreamQuoteVersion{}, &model.UpstreamSaleVersion{}, &model.UpstreamSaleModel{},
	))

	admin := model.User{Username: "quote-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled}
	admin.SetAccessToken("quote-test-admin-token")
	require.NoError(t, db.Create(&admin).Error)
	engine := gin.New()
	engine.Use(sessions.Sessions("session", cookie.NewStore([]byte("quote-test-session-key"))))
	SetApiRouter(engine)

	requestGroup := func(method string, groupID int, action, body string) service.UpstreamGroupPreview {
		t.Helper()
		path := fmt.Sprintf("/api/upstream-quotes/groups/%d%s", groupID, action)
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+admin.GetAccessToken())
		req.Header.Set("New-Api-User", strconv.Itoa(admin.Id))
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var response struct {
			Success bool                         `json:"success"`
			Message string                       `json:"message"`
			Data    service.UpstreamGroupPreview `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		require.True(t, response.Success, response.Message)
		return response.Data
	}

	confirmed := service.UpstreamQuote{
		ModelID: "confirmed-model", Kind: "fixed", Unit: "usd",
		FixedPrice: common.GetPointer(0.25), Endpoints: []string{"openai"},
		Confirmed: true, UsageVerified: true,
	}
	costOnly, usageOnly := confirmed, confirmed
	costOnly.ModelID, costOnly.UsageVerified = "cost-only-model", false
	usageOnly.ModelID, usageOnly.Confirmed = "usage-only-model", false
	draftQuotes := []service.UpstreamQuote{confirmed, costOnly, usageOnly}
	_, err = service.SaveUpstreamImport(service.UpstreamImport{
		Source: "string",
		Groups: []service.UpstreamImportGroup{
			{Name: "Target group", Quotes: draftQuotes},
			{Name: "Other group", Quotes: []service.UpstreamQuote{confirmed}},
		},
	})
	require.NoError(t, err)
	channels, err := service.ListUpstreamQuoteChannels()
	require.NoError(t, err)
	require.Len(t, channels, 1)
	require.Len(t, channels[0].Groups, 2)
	target, other := channels[0].Groups[0], channels[0].Groups[1]
	require.NoError(t, service.SaveUpstreamGroupConfig(target.ID, service.UpstreamGroupConfig{
		Name: target.Name, SalesName: target.SalesName, Protocol: "openai",
		BaseURL: "https://example.com", APIKey: common.GetPointer("test-upstream-key"),
		Multiplier: 2, Revision: target.Revision,
	}))
	beforePublish := requestGroup(http.MethodGet, target.ID, "", "")
	require.NoError(t, service.SetUpstreamGroupListing(target.ID, beforePublish.Revision, 0, true))

	before := requestGroup(http.MethodGet, target.ID, "", "")
	require.True(t, before.Published)
	require.Len(t, before.Quotes, len(draftQuotes))
	for i, quote := range before.Quotes {
		require.Equal(t, draftQuotes[i], quote.Quote)
	}
	otherBefore := requestGroup(http.MethodGet, other.ID, "", "")
	pricesBefore, err := model.PublishedUpstreamPricing()
	require.NoError(t, err)
	require.Len(t, pricesBefore, 1)
	require.Equal(t, confirmed.ModelID, pricesBefore[0].ModelName)
	require.Equal(t, 0.5, pricesBefore[0].ModelPrice)

	body := fmt.Sprintf(`{"revision":%d}`, before.Revision)
	requestGroup(http.MethodPost, target.ID, "/quotes/unconfirm", body)

	after := requestGroup(http.MethodGet, target.ID, "", "")
	require.True(t, after.Published)
	require.Equal(t, before.ActiveVersion, after.ActiveVersion)
	require.Len(t, after.Quotes, len(draftQuotes))
	for i, item := range after.Quotes {
		expected := draftQuotes[i]
		expected.Confirmed, expected.UsageVerified = false, false
		require.Equal(t, expected, item.Quote, expected.ModelID)
	}
	require.Equal(t, otherBefore, requestGroup(http.MethodGet, other.ID, "", ""))
	pricesAfter, err := model.PublishedUpstreamPricing()
	require.NoError(t, err)
	require.Equal(t, pricesBefore, pricesAfter)
}
