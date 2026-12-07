package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestGeek2APIQuoteSnapshot(t *testing.T) {
	snapshot := []byte(`{"code":0,"data":[
		{"platform":"openai","groups":[{"id":24,"name":"Shared","rate_multiplier":0.6}],"models":[
			{"name":"gpt-model","pricing":{"billing_mode":"token","input_price":5,"output_price":0,"cache_read_price":0.5}},
			{"name":"gpt-model","pricing":{"billing_mode":"token","input_price":5,"output_price":0,"cache_read_price":0.5}}
		]},
		{"platform":"gemini","groups":[{"id":24,"name":"Shared","rate_multiplier":0.6}],"models":[
			{"name":"gemini-model","pricing":{"billing_mode":"token","input_price":2,"output_price":12,"is_final_price":true}},
			{"name":"unpriced","pricing":null}
		]},
		{"platform":"deepseek","groups":[{"id":98,"name":"DeepSeek","rate_multiplier":0.7}],"models":[
			{"name":"deepseek-model","pricing":{"billing_mode":"token","input_price":1,"output_price":4,"time_pricing":{
				"timezone":"UTC","peak_pricing_weekly_windows":{"1":[{"start":"09:00","end":"12:00"}],"7":[{"start":"09:00","end":"12:00"}]},
				"off_peak":{"input_price":1,"output_price":4,"cache_write_price":0},
				"peak":{"input_price":2,"output_price":8,"cache_write_price":0}
			}}}
		]}
	]}`)
	imported, err := ParseUpstreamQuoteSnapshot("geek2api", snapshot)
	require.NoError(t, err)
	require.Len(t, imported.Groups, 2)
	shared := imported.Groups[0]
	require.Equal(t, "24", shared.SourceID)
	require.Len(t, shared.Quotes, 3)
	require.Equal(t, 3.0, *shared.Quotes[0].Tiers[0].Input)
	require.Equal(t, 0.0, *shared.Quotes[0].Tiers[0].Output)
	require.Equal(t, 0.3, *shared.Quotes[0].Tiers[0].CacheRead)
	require.Equal(t, 2.0, *shared.Quotes[1].Tiers[0].Input)
	groupRate, appliedRate := upstreamQuoteMultipliers(shared.Quotes[1])
	require.Equal(t, 0.6, *groupRate)
	require.Equal(t, 1.0, *appliedRate)
	require.Equal(t, "unknown", shared.Quotes[2].Kind)
	require.False(t, shared.Quotes[0].Confirmed)

	tiers := imported.Groups[1].Quotes[0].Tiers
	require.Len(t, tiers, 2)
	require.Equal(t, &UpstreamWindow{Timezone: "UTC", Start: 540, End: 720, Weekdays: []int{1, 0}}, tiers[0].Window)
	require.Equal(t, 1.4, *tiers[0].Input)
	require.Equal(t, 0.0, *tiers[0].CacheWrite)
	require.Nil(t, tiers[1].Window)
	require.Equal(t, 0.7, *tiers[1].Input)
}

func TestStringQuoteModelMultipliers(t *testing.T) {
	snapshot := []byte(`{"code":0,"data":{"model_pricing_sections":[{"source_name":"OpenAI","rows":[
		{"models":["gpt-astra"],"billing_mode":"token","price_multiplier":0.2,"effective_input_usd_per_mtok":1.6},
		{"models":["gpt-luna"],"billing_mode":"token","price_multiplier":1.8},
		{"models":["gpt-unpriced"],"billing_mode":"token"}
	]}]}}`)
	imported, err := ParseUpstreamQuoteSnapshot("string", snapshot)
	require.NoError(t, err)
	require.Len(t, imported.Groups, 1)
	quotes := imported.Groups[0].Quotes
	require.Len(t, quotes, 3)
	for index, want := range []float64{0.2, 1.8} {
		group, model := upstreamQuoteMultipliers(quotes[index])
		require.Nil(t, group)
		require.NotNil(t, model)
		require.Equal(t, want, *model)
	}
	_, missing := upstreamQuoteMultipliers(quotes[2])
	require.Nil(t, missing)
	require.Len(t, quotes[0].Tiers, 1)
	require.NotNil(t, quotes[0].Tiers[0].Input)
	require.Equal(t, 1.6, *quotes[0].Tiers[0].Input)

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
	require.NoError(t, db.AutoMigrate(&model.UpstreamQuoteChannel{}, &model.UpstreamQuoteGroup{},
		&model.UpstreamQuoteModel{}, &model.UpstreamQuoteVersion{}, &model.UpstreamSaleVersion{}, &model.UpstreamSaleModel{}, &model.Channel{}))
	_, err = SaveUpstreamImport(imported)
	require.NoError(t, err)
	channels, err := ListUpstreamQuoteChannels()
	require.NoError(t, err)
	require.Len(t, channels, 1)
	require.Len(t, channels[0].Groups, 1)
	require.Nil(t, channels[0].Groups[0].UpstreamMultiplier)
	require.Equal(t, []float64{0.2, 1.8}, channels[0].Groups[0].UpstreamMultipliers)

	t.Run("publish and restore separate sale multipliers", func(t *testing.T) {
		group := channels[0].Groups[0]
		for index, cost := range []float64{2, 18} {
			quote := quotes[index]
			quote.Unit = "usd"
			if index == 0 {
				quote.Kind = "token"
				quote.Tiers = []UpstreamTier{{
					Input: common.GetPointer(cost), Output: common.GetPointer(8.0),
					CacheWrite: common.GetPointer(4.0), Cache1h: common.GetPointer(4.0),
				}}
				quote.Endpoints = []string{"openai", "openai-response"}
				require.EqualValues(t, "openai-response", upstreamModelTestEndpoint("openai", quote))
			} else {
				quote.Kind = "fixed"
				quote.FixedPrice = common.GetPointer(cost)
				quote.Endpoints = []string{"openai"}
			}
			quote.Confirmed, quote.UsageVerified = true, true
			require.NoError(t, SaveUpstreamModelQuote(group.ID, group.Revision+index, quote))
		}
		rates := model.UpstreamSaleMultipliers{
			{Upstream: 0.2, Sale: 0.3},
			{Upstream: 1.8, Sale: 2},
		}
		config := UpstreamGroupConfig{
			Name: group.Name, SalesName: group.SalesName, Protocol: "openai",
			APIKey: common.GetPointer("test-key"), BaseURL: "https://www.string.ink",
			Multiplier: 1, SaleMultipliers: &rates, Revision: group.Revision + 2,
		}
		require.NoError(t, SaveUpstreamGroupConfig(group.ID, config))
		preview, err := PreviewUpstreamGroup(group.ID, nil)
		require.NoError(t, err)
		require.Equal(t, rates, preview.SaleMultipliers)
		require.NotNil(t, preview.Quotes[0].Sale)
		require.NotNil(t, preview.Quotes[1].Sale)
		amount, _, err := billingexpr.RunExpr(preview.Quotes[0].Sale.Expression, billingexpr.TokenParams{P: 1e6})
		require.NoError(t, err)
		require.InDelta(t, 3, amount/1e6, 1e-9)
		require.InDelta(t, 20, preview.Quotes[1].Sale.FixedPrice, 1e-9)
		require.NoError(t, SetUpstreamGroupListing(group.ID, preview.Revision, 0, true))
		published, err := PreviewUpstreamGroup(group.ID, nil)
		require.NoError(t, err)
		require.Equal(t, rates, published.Versions[0].SaleMultipliers)
		channels, err := ListUpstreamQuoteChannels()
		require.NoError(t, err)
		require.Equal(t, []float64{0.3, 2}, channels[0].Groups[0].PublishedMultipliers)
		publishedMultipliers, err := PublishedUpstreamGroupMultipliers()
		require.NoError(t, err)
		require.Equal(t, []float64{0.3, 2}, publishedMultipliers[model.UpstreamSaleGroupKey(group.ID)])

		incompleteRates := rates[:1]
		config.Revision, config.SaleMultipliers = published.Revision, &incompleteRates
		require.NoError(t, SaveUpstreamGroupConfig(group.ID, config))
		require.ErrorContains(t, SetUpstreamGroupListing(group.ID, config.Revision+1, 0, true),
			"set a sales multiplier for this upstream multiplier")
		comparison, err := CompareUpstreamQuotes(UpstreamComparison{Model: quotes[1].ModelID, Published: true})
		require.NoError(t, err)
		require.Len(t, comparison, 1)
		require.Empty(t, comparison[0].Error)
		require.InDelta(t, 20, comparison[0].Sale, 1e-9)

		require.NoError(t, SetUpstreamGroupListing(group.ID, config.Revision+1, published.ActiveVersion, true))
		saleGroup := model.UpstreamSaleGroupKey(group.ID)
		tokenRoute, err := model.ResolveUpstreamSaleRoute(saleGroup, quotes[0].ModelID)
		require.NoError(t, err)
		require.NotNil(t, tokenRoute)
		require.NotEqual(t, published.ActiveVersion, tokenRoute.Version)
		require.Equal(t, common.GetPointer(0.3), tokenRoute.FinalMultiplier)
		require.True(t, tokenRoute.ChatViaResponses)
		require.True(t, UpstreamEndpointAllowed("/v1/chat/completions", tokenRoute))
		require.True(t, UpstreamEndpointAllowed("/v1/responses", tokenRoute))
		amount, _, err = billingexpr.RunExpr(tokenRoute.Expression, billingexpr.TokenParams{P: 1e6, CC: 1e6})
		require.NoError(t, err)
		require.InDelta(t, 9, amount/1e6, 1e-9)

		route, err := model.ResolveUpstreamSaleRoute(saleGroup, quotes[1].ModelID)
		require.NoError(t, err)
		require.NotNil(t, route)
		require.Equal(t, tokenRoute.Version, route.Version)
		require.Equal(t, common.GetPointer(2.0), route.FinalMultiplier)
		require.InDelta(t, 20, route.FixedPrice, 1e-9)
		require.False(t, route.ChatViaResponses)
	})
}

func TestAnthropicUpstreamQuotePublishesChatCompletions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.UpstreamSaleVersion{}, &model.UpstreamSaleModel{}))

	group := model.UpstreamQuoteGroup{ID: 1, APIKey: "test-key", BaseURL: "https://example.com", Protocol: "anthropic"}
	quote := UpstreamQuote{
		ModelID: "claude-sonnet-5-5", Kind: "token", Unit: "usd", Confirmed: true, UsageVerified: true,
		Tiers:     []UpstreamTier{{Input: common.GetPointer(1.0), Output: common.GetPointer(5.0), Cache1h: common.GetPointer(2.0)}},
		Endpoints: []string{string(constant.EndpointTypeAnthropic)},
	}
	native, err := upstreamSalePrice(group, quote, 1)
	require.NoError(t, err)
	require.False(t, UpstreamEndpointAllowed("/v1/chat/completions", &model.UpstreamSaleRoute{Endpoints: native.Endpoints}))

	quote.Endpoints = append(quote.Endpoints, string(constant.EndpointTypeOpenAI))
	price, err := upstreamSalePrice(group, quote, 1)
	require.NoError(t, err)
	require.Equal(t, native.Expression, price.Expression)
	require.False(t, price.ChatViaResponses)
	require.Equal(t, constant.EndpointTypeAnthropic, upstreamModelTestEndpoint(group.Protocol, quote))
	route := &model.UpstreamSaleRoute{Endpoints: price.Endpoints}
	require.True(t, UpstreamEndpointAllowed("/v1/messages", route))
	require.True(t, UpstreamEndpointAllowed("/v1/chat/completions", route))
	require.False(t, UpstreamEndpointAllowed("/v1/responses", route))

	preview := UpstreamGroupPreview{UpstreamQuoteGroup: group, Quotes: []UpstreamQuotePreview{{Quote: quote, Sale: &price}}}
	version := model.UpstreamSaleVersion{GroupID: group.ID, Protocol: group.Protocol}
	require.NoError(t, publishUpstreamGroup(db, preview, &version, 0))
	restored := model.UpstreamSaleVersion{GroupID: group.ID, Protocol: group.Protocol}
	require.NoError(t, publishUpstreamGroup(db, preview, &restored, version.ID))
	var channel model.Channel
	require.NoError(t, db.First(&channel, restored.ChannelID).Error)
	require.Equal(t, constant.ChannelTypeAnthropic, channel.Type)
	var restoredPrice model.UpstreamSaleModel
	require.NoError(t, db.Where("version_id = ?", restored.ID).Take(&restoredPrice).Error)
	require.Equal(t, price.Endpoints, restoredPrice.Endpoints)
	require.Equal(t, native.Expression, restoredPrice.Expression)

	quote.Endpoints = []string{string(constant.EndpointTypeOpenAI)}
	require.Equal(t, constant.EndpointTypeOpenAI, upstreamModelTestEndpoint(group.Protocol, quote))
	quote.Endpoints = []string{string(constant.EndpointTypeOpenAIResponse)}
	_, err = upstreamSalePrice(group, quote, 1)
	require.ErrorContains(t, err, "does not match the group's API protocol")
}

func TestListUpstreamQuoteChannelsPublishedGroups(t *testing.T) {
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
	require.NoError(t, db.AutoMigrate(&model.UpstreamQuoteChannel{}, &model.UpstreamQuoteGroup{},
		&model.UpstreamQuoteModel{}, &model.UpstreamQuoteVersion{}, &model.UpstreamSaleVersion{}, &model.UpstreamSaleModel{}, &model.Channel{}))
	channel := model.UpstreamQuoteChannel{Source: "string", Name: "String AI"}
	require.NoError(t, db.Create(&channel).Error)
	for index, tc := range []struct {
		name            string
		status          int
		published       bool
		markup          float64
		finalMultiplier *float64
		wantMultipliers []float64
	}{
		{name: "enabled", status: common.ChannelStatusEnabled, published: true, markup: 1.5,
			finalMultiplier: common.GetPointer(0.8), wantMultipliers: []float64{0.8}},
		{name: "legacy", status: common.ChannelStatusEnabled, published: true, markup: 1.5,
			wantMultipliers: []float64{0.3}},
		{name: "disabled", status: common.ChannelStatusManuallyDisabled},
		{name: "unlisted"},
	} {
		group := model.UpstreamQuoteGroup{ChannelID: channel.ID, SourceGroup: tc.name, Name: tc.name,
			Multiplier: 9, FinalMultiplier: common.GetPointer(9.0)}
		require.NoError(t, db.Create(&group).Error)
		version := model.UpstreamSaleVersion{GroupID: group.ID, Markup: tc.markup, FinalMultiplier: tc.finalMultiplier}
		if tc.status > 0 {
			relayChannel := model.Channel{Status: tc.status}
			require.NoError(t, db.Create(&relayChannel).Error)
			version.ChannelID = relayChannel.Id
		}
		require.NoError(t, db.Create(&version).Error)
		quoteVersion := model.UpstreamQuoteVersion{GroupID: group.ID,
			Snapshot: `{"model_id":"test-model","reference":{"row":{"price_multiplier":0.2}}}`}
		require.NoError(t, db.Create(&quoteVersion).Error)
		require.NoError(t, db.Create(&model.UpstreamSaleModel{
			VersionID: version.ID, ModelName: "test-model", QuoteVersion: quoteVersion.ID,
		}).Error)
		require.NoError(t, db.Model(&group).Update("active_version", version.ID).Error)
		channels, err := ListUpstreamQuoteChannels()
		require.NoError(t, err)
		require.Len(t, channels, 1)
		groups := channels[0].Groups
		require.Len(t, groups, index+1)
		require.Equal(t, tc.published, groups[index].Published, tc.name)
		require.Equal(t, tc.wantMultipliers, groups[index].PublishedMultipliers, tc.name)
		preview, err := PreviewUpstreamGroup(group.ID, nil)
		require.NoError(t, err)
		require.Equal(t, tc.published, preview.Published, tc.name)
	}
}

func TestStringQuoteStoredSnapshotPricing(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.UpstreamQuoteGroup{}, &model.UpstreamQuoteModel{},
		&model.UpstreamQuoteVersion{}, &model.UpstreamSaleVersion{}))

	group := model.UpstreamQuoteGroup{ChannelID: 1, SourceGroup: "openai:2", Protocol: "openai", Multiplier: 1}
	require.NoError(t, db.Create(&group).Error)
	// Seed the JSON shape saved before String AI multipliers were exposed.
	version := model.UpstreamQuoteVersion{GroupID: group.ID, Snapshot: `{
		"model_id":"gpt-astra","kind":"token","unit":"usd","confirmed":true,"usage_verified":true,
		"endpoints":["openai"],"tiers":[{"name":"base","input":1.6,"output":8}],
		"reference":{"row":{"price_multiplier":0.2,"input_usd_per_mtok":8,"output_usd_per_mtok":40,
			"effective_input_usd_per_mtok":1.6,"effective_output_usd_per_mtok":8},"credits_fx_rate":1}
	}`}
	require.NoError(t, db.Create(&version).Error)
	require.NoError(t, db.Create(&model.UpstreamQuoteModel{
		GroupID: group.ID, ModelID: "gpt-astra", QuoteVersion: version.ID,
	}).Error)

	for _, tc := range []struct {
		name   string
		markup float64
		want   float64
	}{
		{name: "at upstream cost", markup: 1, want: 0.24},
		{name: "with local markup", markup: 1.5, want: 0.36},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preview, err := previewUpstreamGroup(db, group.ID, &tc.markup)
			require.NoError(t, err)
			require.Len(t, preview.Quotes, 1)
			item := preview.Quotes[0]
			require.Equal(t, version.ID, item.QuoteVersion)
			require.NotNil(t, item.UpstreamMultiplier)
			require.Equal(t, 0.2, *item.UpstreamMultiplier)
			require.Empty(t, item.Error)
			require.NotNil(t, item.Sale)
			amount, _, err := billingexpr.RunExpr(item.Sale.Expression, billingexpr.TokenParams{
				P: 100_000, C: 10_000, Len: 100_000,
			})
			require.NoError(t, err)
			require.InDelta(t, tc.want, amount/1e6, 1e-9)
		})
	}
}

func TestDefaultUpstreamGroupProtocol(t *testing.T) {
	haiku := UpstreamQuote{ModelID: "claude-haiku-4-5-20251001", Kind: "token", Endpoints: []string{"anthropic"}}
	openAI := UpstreamQuote{Kind: "token", Endpoints: []string{"openai", "openai-response"}}
	tests := []struct {
		name   string
		quotes []UpstreamQuote
		want   string
	}{
		{"Anthropic quotes", []UpstreamQuote{haiku}, "anthropic"},
		{"OpenAI quotes", []UpstreamQuote{openAI}, "openai"},
		{"mixed protocols", []UpstreamQuote{haiku, openAI}, "openai"},
		{"missing endpoint", []UpstreamQuote{haiku, {Kind: "fixed"}}, "openai"},
		{"media alongside Claude", []UpstreamQuote{{Kind: "image"}, haiku}, "anthropic"},
		{"no quotes", nil, "openai"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := defaultUpstreamGroupProtocol(tt.quotes); got != tt.want {
				t.Errorf("default protocol = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSaveUpstreamImportRepairsExistingAnthropicGroup(t *testing.T) {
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
	require.NoError(t, db.AutoMigrate(&model.UpstreamQuoteChannel{}, &model.UpstreamQuoteGroup{},
		&model.UpstreamQuoteModel{}, &model.UpstreamQuoteVersion{}))

	haiku := UpstreamQuote{ModelID: "claude-haiku-4-5-20251001", Kind: "token", Endpoints: []string{"anthropic"}}
	openAI := UpstreamQuote{ModelID: "gpt-4.1", Kind: "token", Endpoints: []string{"openai"}}
	input := UpstreamImport{Source: "kedaya", Groups: []UpstreamImportGroup{
		{Name: "Claude only", Quotes: []UpstreamQuote{haiku}},
		{Name: "Mixed", Quotes: []UpstreamQuote{haiku, openAI}},
	}}
	channel, err := SaveUpstreamImport(input)
	require.NoError(t, err)
	// Simulate groups created before the importer inferred their protocol.
	require.NoError(t, db.Model(&model.UpstreamQuoteGroup{}).Where("channel_id = ?", channel.ID).Update("protocol", "openai").Error)

	input.ChannelID = channel.ID
	input.Groups[1].Quotes = []UpstreamQuote{haiku}
	_, err = SaveUpstreamImport(input)
	require.NoError(t, err)
	var groups []model.UpstreamQuoteGroup
	require.NoError(t, db.Where("channel_id = ?", channel.ID).Order("id").Find(&groups).Error)
	require.Len(t, groups, 2)
	require.Equal(t, "anthropic", groups[0].Protocol)
	require.Equal(t, 2, groups[0].Revision)
	require.Equal(t, "openai", groups[1].Protocol, "the mixed group still retains its previously imported OpenAI quote")
}

func TestValidateUpstreamGroupBaseURL(t *testing.T) {
	for _, base := range []string{
		"https://www.string.ink",
		"https://ai.qpcmqam.cn/v1",
		"https://example.com/custom/path",
	} {
		require.NoError(t, validateUpstreamGroupBaseURL(base), base)
	}
	for _, base := range []string{
		"http://www.string.ink",
		"https://www.string.ink:8080",
		"https://www.string.ink?key=1",
		"https://user:pass@www.string.ink",
		"https://",
		"not-a-url",
	} {
		require.Error(t, validateUpstreamGroupBaseURL(base), base)
	}
}
