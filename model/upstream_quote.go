package model

import (
	"database/sql/driver"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"gorm.io/gorm"
)

type UpstreamQuoteChannel struct {
	ID                   int    `json:"id"`
	Source               string `json:"source" gorm:"size:32;uniqueIndex;not null"`
	Name                 string `json:"name"`
	SourceURL            string `json:"source_url"`
	Imported             int64  `json:"imported_at"`
	UpstreamQuoteBalance `gorm:"embedded"`
}

type UpstreamQuoteBalance struct {
	Balance          *float64 `json:"balance,omitempty"`
	BalanceCurrency  string   `json:"balance_currency,omitempty"`
	BalanceUpdatedAt int64    `json:"balance_updated_at,omitempty"`
}

type UpstreamSaleMultiplier struct {
	Upstream float64 `json:"upstream"`
	Sale     float64 `json:"sale"`
}

// UpstreamSaleMultipliers stores pricing rules as portable TEXT in all databases.
type UpstreamSaleMultipliers []UpstreamSaleMultiplier

func (rates *UpstreamSaleMultipliers) Scan(value any) error {
	*rates = nil
	switch value := value.(type) {
	case nil:
		return nil
	case string:
		if value == "" {
			return nil
		}
		return common.UnmarshalJsonStr(value, rates)
	case []byte:
		if len(value) == 0 {
			return nil
		}
		return common.Unmarshal(value, rates)
	default:
		return fmt.Errorf("unsupported sales multiplier storage type %T", value)
	}
}

func (rates UpstreamSaleMultipliers) Value() (driver.Value, error) {
	if len(rates) == 0 {
		return nil, nil
	}
	data, err := common.Marshal(rates)
	return string(data), err
}

type UpstreamQuoteGroup struct {
	ID                   int                     `json:"id"`
	ChannelID            int                     `json:"channel_id" gorm:"uniqueIndex:idx_upstream_group_source;not null"`
	SourceGroup          string                  `json:"source_group" gorm:"size:64;uniqueIndex:idx_upstream_group_source;not null"`
	OriginalName         string                  `json:"original_name"`
	Name                 string                  `json:"name"`
	SalesName            string                  `json:"sales_name"`
	APIKey               string                  `json:"-" gorm:"type:text"`
	KeyHint              string                  `json:"key_hint" gorm:"-"`
	BaseURL              string                  `json:"base_url"`
	Protocol             string                  `json:"protocol"`
	Multiplier           float64                 `json:"multiplier"`
	FinalMultiplier      *float64                `json:"final_multiplier,omitempty"`
	SaleMultipliers      UpstreamSaleMultipliers `json:"sale_multipliers,omitempty" gorm:"type:text"`
	UpstreamMultiplier   *float64                `json:"upstream_multiplier,omitempty" gorm:"-"`
	UpstreamMultipliers  []float64               `json:"upstream_multipliers,omitempty" gorm:"-"`
	CreditCost           float64                 `json:"credit_cost"`
	Revision             int                     `json:"revision"`
	ActiveVersion        int                     `json:"active_version"`
	Published            bool                    `json:"published" gorm:"-"`
	PublishedMultipliers []float64               `json:"published_multipliers,omitempty" gorm:"-"`
}

type UpstreamQuoteModel struct {
	ID             int    `json:"id"`
	GroupID        int    `json:"group_id" gorm:"uniqueIndex:idx_upstream_model;not null"`
	ModelID        string `json:"model_id" gorm:"size:191;uniqueIndex:idx_upstream_model;not null"`
	QuoteVersion   int    `json:"quote_version"`
	LastSeenImport int64  `json:"last_seen_import"`
}

type UpstreamQuoteVersion struct {
	ID         int    `json:"id"`
	GroupID    int    `json:"group_id" gorm:"index;not null"`
	Digest     string `json:"-" gorm:"size:64;index;not null"`
	Snapshot   string `json:"-" gorm:"type:text;not null"`
	ImportedAt int64  `json:"imported_at"`
}

type UpstreamSaleVersion struct {
	ID              int                     `json:"id"`
	GroupID         int                     `json:"group_id" gorm:"index;not null"`
	ChannelID       int                     `json:"channel_id"`
	Markup          float64                 `json:"multiplier"`
	FinalMultiplier *float64                `json:"final_multiplier,omitempty"`
	SaleMultipliers UpstreamSaleMultipliers `json:"sale_multipliers,omitempty" gorm:"type:text"`
	CreditCost      float64                 `json:"-"`
	Protocol        string                  `json:"-"`
	CreatedAt       int64                   `json:"created_at"`
}

type UpstreamSaleModel struct {
	ID               int      `json:"id"`
	VersionID        int      `json:"version_id" gorm:"uniqueIndex:idx_upstream_sale_model;not null"`
	ModelName        string   `json:"model_name" gorm:"size:191;uniqueIndex:idx_upstream_sale_model;not null"`
	UpstreamName     string   `json:"upstream_name"`
	QuoteVersion     int      `json:"quote_version"`
	Expression       string   `json:"expression" gorm:"type:text"`
	FixedPrice       float64  `json:"fixed_price"`
	Fixed            bool     `json:"fixed"`
	FinalMultiplier  *float64 `json:"final_multiplier,omitempty"`
	Endpoints        string   `json:"endpoints"`
	ChatViaResponses bool     `json:"chat_via_responses,omitempty" gorm:"not null;default:false"`
}

type UpstreamSaleRoute struct {
	Channel          Channel
	Group            string
	SalesName        string
	FinalMultiplier  *float64
	Version          int
	QuoteVersion     int
	Expression       string
	FixedPrice       float64
	Fixed            bool
	Endpoints        []constant.EndpointType
	ChatViaResponses bool
}

// upstreamSaleClientEndpoints adds client formats handled by the published channel's relay adaptor.
func upstreamSaleClientEndpoints(channelType int, published string) ([]constant.EndpointType, bool) {
	var endpoints []constant.EndpointType
	for _, endpoint := range strings.Split(published, ",") {
		if endpoint != "" {
			endpoints = append(endpoints, constant.EndpointType(endpoint))
		}
	}

	hasChat := slices.Contains(endpoints, constant.EndpointTypeOpenAI)
	var compatible []constant.EndpointType
	chatViaResponses := false
	switch channelType {
	case constant.ChannelTypeAnthropic:
		if slices.Contains(endpoints, constant.EndpointTypeAnthropic) {
			compatible = []constant.EndpointType{constant.EndpointTypeOpenAI}
		}
	case constant.ChannelTypeOpenAI:
		hasResponses := slices.Contains(endpoints, constant.EndpointTypeOpenAIResponse)
		if hasChat || hasResponses {
			compatible = []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeAnthropic, constant.EndpointTypeGemini}
			chatViaResponses = !hasChat
		}
	}
	for _, endpoint := range compatible {
		if !slices.Contains(endpoints, endpoint) {
			endpoints = append(endpoints, endpoint)
		}
	}
	return endpoints, chatViaResponses
}

const upstreamGroupPrefix = "upstream-sale-"

func UpstreamSaleGroupKey(id int) string {
	return upstreamGroupPrefix + strconv.Itoa(id)
}

func IsUpstreamSaleGroup(key string) bool {
	return strings.HasPrefix(key, upstreamGroupPrefix)
}

func ExcludeUpstreamSaleChannels(db *gorm.DB) *gorm.DB {
	return db.Where(commonGroupCol+" NOT LIKE ?", upstreamGroupPrefix+"%")
}

func activeUpstreamSaleModels() *gorm.DB {
	return DB.Table("upstream_sale_models AS sale").
		Joins("JOIN upstream_sale_versions AS ver ON ver.id = sale.version_id").
		Joins("JOIN upstream_quote_groups AS grp ON grp.id = ver.group_id AND grp.active_version = ver.id").
		Joins("JOIN channels AS ch ON ch.id = ver.channel_id").
		Where("ch.status = ?", common.ChannelStatusEnabled)
}

func ResolveUpstreamSaleRoute(group, modelName string) (*UpstreamSaleRoute, error) {
	id, err := strconv.Atoi(strings.TrimPrefix(group, upstreamGroupPrefix))
	if err != nil || group != UpstreamSaleGroupKey(id) {
		return nil, nil
	}
	var row struct {
		Channel               `gorm:"embedded"`
		Version, QuoteVersion int
		Expression, Endpoints string
		ModelName, SalesName  string
		FinalMultiplier       *float64
		Fixed                 bool
		FixedPrice            float64
		ChatViaResponses      bool
	}
	result := activeUpstreamSaleModels().Where("grp.id = ? AND sale.model_name = ?", id, modelName).
		Select("ch.*, grp.sales_name, COALESCE(sale.final_multiplier, ver.final_multiplier) AS final_multiplier, ver.id AS version, " +
			"sale.model_name, sale.quote_version, sale.expression, sale.endpoints, sale.fixed, sale.fixed_price, sale.chat_via_responses").Limit(1).Scan(&row)
	if result.Error != nil || result.RowsAffected == 0 || row.Group != group || row.ModelName != modelName || row.Key == "" {
		return nil, result.Error
	}
	endpoints, chatViaResponses := upstreamSaleClientEndpoints(row.Type, row.Endpoints)
	return &UpstreamSaleRoute{
		Channel: row.Channel, Group: group, SalesName: row.SalesName, FinalMultiplier: row.FinalMultiplier,
		Version: row.Version, QuoteVersion: row.QuoteVersion,
		Expression: row.Expression, FixedPrice: row.FixedPrice, Fixed: row.Fixed, Endpoints: endpoints,
		ChatViaResponses: row.ChatViaResponses || chatViaResponses,
	}, nil
}

type PublishedUpstreamGroup struct {
	Name            string
	FinalMultiplier *float64
}

func PublishedUpstreamGroups() map[string]PublishedUpstreamGroup {
	if DB == nil {
		return nil
	}
	var rows []struct {
		ID int
		PublishedUpstreamGroup
	}
	DB.Table("upstream_quote_groups AS grp").Select("grp.id, grp.sales_name AS name, ver.final_multiplier").
		Joins("JOIN upstream_sale_versions AS ver ON ver.id = grp.active_version").
		Joins("JOIN channels AS ch ON ch.id = ver.channel_id").
		Where("ch.status = ?", common.ChannelStatusEnabled).Scan(&rows)
	groups := make(map[string]PublishedUpstreamGroup, len(rows))
	for _, row := range rows {
		groups[UpstreamSaleGroupKey(row.ID)] = row.PublishedUpstreamGroup
	}
	return groups
}

func PublishedUpstreamGroupModels(group string) map[string][]constant.EndpointType {
	id, err := strconv.Atoi(strings.TrimPrefix(group, upstreamGroupPrefix))
	if err != nil || group != UpstreamSaleGroupKey(id) {
		return nil
	}
	var rows []struct {
		ModelName, Endpoints string
		ChannelType          int
	}
	activeUpstreamSaleModels().Where("grp.id = ?", id).
		Select("sale.model_name, sale.endpoints, ch.type AS channel_type").Scan(&rows)
	models := make(map[string][]constant.EndpointType, len(rows))
	for _, row := range rows {
		models[row.ModelName], _ = upstreamSaleClientEndpoints(row.ChannelType, row.Endpoints)
	}
	return models
}

func PublishedUpstreamPricing() ([]Pricing, error) {
	prices, _, err := PublishedUpstreamPricingWithVendors()
	return prices, err
}

// PublishedUpstreamPricingWithVendors returns metadata and vendors from the same lookup.
func PublishedUpstreamPricingWithVendors() ([]Pricing, []PricingVendor, error) {
	var rows []struct {
		UpstreamSaleModel   `gorm:"embedded"`
		GroupID             int
		ChannelType         int
		SalesName           string
		EffectiveMultiplier *float64
	}
	err := activeUpstreamSaleModels().Select("sale.*, grp.id AS group_id, grp.sales_name, ch.type AS channel_type, COALESCE(sale.final_multiplier, ver.final_multiplier) AS effective_multiplier").Order("grp.id, sale.model_name").Scan(&rows).Error
	if err != nil {
		return nil, nil, err
	}
	modelNames := make([]string, 0, len(rows))
	for _, row := range rows {
		modelNames = append(modelNames, row.ModelName)
	}
	metaMap, vendors, err := loadPricingMetadata(modelNames)
	if err != nil {
		return nil, nil, err
	}
	prices := make([]Pricing, 0, len(rows))
	for _, row := range rows {
		group := UpstreamSaleGroupKey(row.GroupID)
		price := Pricing{ModelName: row.ModelName, EnableGroup: []string{group}, SaleGroup: group, SaleGroupName: row.SalesName}
		meta := metaMap[row.ModelName]
		price.VendorID = meta.VendorID
		price.Description = meta.Description
		price.Icon = meta.Icon
		price.Tags = meta.Tags
		price.SaleGroupMultiplier = row.EffectiveMultiplier
		price.SupportedEndpointTypes, _ = upstreamSaleClientEndpoints(row.ChannelType, row.Endpoints)
		if row.Fixed {
			price.QuotaType = 1
			price.ModelPrice = row.FixedPrice
		} else {
			price.BillingMode = billing_setting.BillingModeTieredExpr
			price.BillingExpr = row.Expression
		}
		prices = append(prices, price)
	}
	return prices, vendors, nil
}
