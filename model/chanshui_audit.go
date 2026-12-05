package model

import (
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// ChanshuiAudit records one quality audit started against a channel + model.
// The full verdict stays local so it outlives the upstream 24h retention.
type ChanshuiAudit struct {
	Id           int     `json:"id" gorm:"primaryKey"`
	ChannelId    int     `json:"channel_id" gorm:"index"`
	Model        string  `json:"model" gorm:"type:varchar(191)"`
	Protocol     string  `json:"protocol" gorm:"type:varchar(32)"`
	Sections     string  `json:"sections" gorm:"type:text"`
	RemoteId     string  `json:"remote_id" gorm:"type:varchar(64);index"`
	PollUrl      string  `json:"poll_url" gorm:"type:varchar(255)"`
	Status       string  `json:"status" gorm:"type:varchar(32)"`
	Verdict      string  `json:"verdict" gorm:"type:text"`
	Probes       string  `json:"probes" gorm:"type:text"`
	ErrorMessage string  `json:"error_message" gorm:"type:varchar(512)"`
	TotalScore   float64 `json:"total_score"`
	CreatedAt    int64   `json:"created_at" gorm:"bigint;index"`
	UpdatedAt    int64   `json:"updated_at" gorm:"bigint"`
	FinishedAt   int64   `json:"finished_at" gorm:"bigint"`
	ExpiresAt    int64   `json:"expires_at" gorm:"bigint"`

	// Groups is the channel's group list at audit time. It is expanded into
	// ChanshuiAuditGroup rows on insert and never persisted on this row.
	Groups []string `json:"-" gorm:"-"`
}

// ChanshuiAuditGroup maps an audit to the groups its channel belonged to.
type ChanshuiAuditGroup struct {
	AuditId int    `json:"audit_id" gorm:"primaryKey"`
	Group   string `json:"group" gorm:"type:varchar(64);primaryKey"`
}

// ChanshuiGroupScore is one point in the user-facing score timeline.
type ChanshuiGroupScore struct {
	CreatedAt   int64   `json:"created_at"`
	Score       float64 `json:"score"`
	SampleCount int     `json:"sample_count"`
}

func InsertChanshuiAudit(a *ChanshuiAudit) error {
	now := common.GetTimestamp()
	if a.CreatedAt == 0 {
		a.CreatedAt = now
	}
	if a.UpdatedAt == 0 {
		a.UpdatedAt = now
	}
	// Capture the groups before Create clears transient fields.
	groups := append([]string(nil), a.Groups...)
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(a).Error; err != nil {
			return err
		}
		seen := make(map[string]bool)
		for _, g := range groups {
			g = strings.TrimSpace(g)
			if g == "" || seen[g] {
				continue
			}
			seen[g] = true
			if err := tx.Create(&ChanshuiAuditGroup{AuditId: a.Id, Group: g}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func GetChanshuiAudit(id int) (*ChanshuiAudit, error) {
	var a ChanshuiAudit
	err := DB.First(&a, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func UpdateChanshuiAudit(a *ChanshuiAudit) error {
	a.UpdatedAt = common.GetTimestamp()
	return DB.Save(a).Error
}

func ListChanshuiAuditsByChannel(channelID, limit int) ([]ChanshuiAudit, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var rows []ChanshuiAudit
	err := DB.Where("channel_id = ?", channelID).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Find(&rows).Error
	return rows, err
}

// ListChanshuiGroupScores returns the score timeline for (group, model).
// Audits created at the same second are collapsed into one point using the
// lowest score, which is the conservative signal for a "watered down" model.
func ListChanshuiGroupScores(group, modelName string, limit int) ([]ChanshuiGroupScore, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var rows []ChanshuiAudit
	err := DB.Table("chanshui_audits").
		Select("chanshui_audits.id, chanshui_audits.created_at, chanshui_audits.total_score").
		Joins("JOIN chanshui_audit_groups ON chanshui_audit_groups.audit_id = chanshui_audits.id").
		Where("chanshui_audit_groups."+commonGroupCol+" = ?", group).
		Where("chanshui_audits.model = ?", modelName).
		Where("chanshui_audits.status IN ?", []string{"done", "partial"}).
		// A 0 score is a real (and the most damning) result — a partial audit
		// whose sections all failed reports total.score = 0. Terminal statuses
		// alone are enough to prove the verdict has been scored.
		Order("chanshui_audits.created_at DESC, chanshui_audits.id DESC").
		Limit(500).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	buckets := make(map[int64]*ChanshuiGroupScore)
	for _, row := range rows {
		b, ok := buckets[row.CreatedAt]
		if !ok {
			b = &ChanshuiGroupScore{CreatedAt: row.CreatedAt, Score: row.TotalScore}
			buckets[row.CreatedAt] = b
		}
		b.SampleCount++
		if row.TotalScore < b.Score {
			b.Score = row.TotalScore
		}
	}
	scores := make([]ChanshuiGroupScore, 0, len(buckets))
	for _, b := range buckets {
		scores = append(scores, *b)
	}
	sortGroupScores(scores)
	if len(scores) > limit {
		scores = scores[:limit]
	}
	return scores, nil
}

func sortGroupScores(scores []ChanshuiGroupScore) {
	for i := 1; i < len(scores); i++ {
		for j := i; j > 0 && scores[j].CreatedAt > scores[j-1].CreatedAt; j-- {
			scores[j], scores[j-1] = scores[j-1], scores[j]
		}
	}
}

// ChanshuiModelCard is one aggregated quality-test card for a (group, model)
// pair: the latest score plus how often the model has been audited.
type ChanshuiModelCard struct {
	Group       string  `json:"group"`
	Model       string  `json:"model"`
	LatestScore float64 `json:"latest_score"`
	BestScore   float64 `json:"best_score"`
	AuditCount  int     `json:"audit_count"`
	LastAuditAt int64   `json:"last_audit_at"`
}

// ListChanshuiModelCards aggregates every audited (group, model) pair into
// card data. Only terminal audits count; channel identifiers never leave
// the DB layer.
func ListChanshuiModelCards() ([]ChanshuiModelCard, error) {
	var rows []ChanshuiModelCard
	// "group" is a reserved word: quote the alias for cross-DB scanning
	// (GORM maps the alias back to the struct field transparently).
	err := DB.Table("chanshui_audits").
		Select("chanshui_audit_groups."+commonGroupCol+" AS "+commonGroupCol+", "+
			"chanshui_audits.model AS model, "+
			"MAX(chanshui_audits.total_score) AS best_score, "+
			"COUNT(*) AS audit_count, "+
			"MAX(chanshui_audits.created_at) AS last_audit_at").
		Joins("JOIN chanshui_audit_groups ON chanshui_audit_groups.audit_id = chanshui_audits.id").
		Where("chanshui_audits.status IN ?", []string{"done", "partial"}).
		Group("chanshui_audit_groups." + commonGroupCol + ", chanshui_audits.model").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	// Latest score per pair cannot be expressed portably across SQLite/MySQL/PG
	// (no window functions on MySQL 5.7), so resolve it with one follow-up
	// query per distinct pair and stitch in Go.
	if len(rows) == 0 {
		return rows, nil
	}
	latest := map[string]float64{}
	for _, row := range rows {
		var top ChanshuiAudit
		// The follow-up must filter by BOTH group and model — filtering by
		// model alone would leak another group's latest score into this card.
		err := DB.Table("chanshui_audits").
			Select("chanshui_audits.total_score").
			Joins("JOIN chanshui_audit_groups ON chanshui_audit_groups.audit_id = chanshui_audits.id").
			Where("chanshui_audit_groups."+commonGroupCol+" = ?", row.Group).
			Where("chanshui_audits.model = ?", row.Model).
			Where("chanshui_audits.status IN ?", []string{"done", "partial"}).
			Order("chanshui_audits.created_at DESC, chanshui_audits.id DESC").
			Limit(1).
			Scan(&top).Error
		if err != nil {
			continue
		}
		latest[row.Group+"\x00"+row.Model] = top.TotalScore
	}
	for i := range rows {
		key := rows[i].Group + "\x00" + rows[i].Model
		rows[i].LatestScore = latest[key]
	}
	// Best-effort ordering: newest audit first.
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].LastAuditAt != rows[j].LastAuditAt {
			return rows[i].LastAuditAt > rows[j].LastAuditAt
		}
		return rows[i].Model < rows[j].Model
	})
	return rows, nil
}

// ListPendingChanshuiAuditIDs returns audits that were still running when the
// process last stopped, so their background polling can be resumed on startup.
func ListPendingChanshuiAuditIDs() ([]int, error) {
	var ids []int
	err := DB.Model(&ChanshuiAudit{}).
		Where("status IN ?", []string{"queued", "running"}).
		Pluck("id", &ids).Error
	return ids, err
}

func CleanupChanshuiAudits(maxAgeSeconds int64) {
	if maxAgeSeconds <= 0 {
		maxAgeSeconds = 30 * 24 * 3600
	}
	cutoff := common.GetTimestamp() - maxAgeSeconds
	var ids []int
	if err := DB.Model(&ChanshuiAudit{}).Where("created_at < ?", cutoff).Pluck("id", &ids).Error; err != nil {
		common.SysLog("failed to list expired chanshui audits: " + err.Error())
		return
	}
	if len(ids) == 0 {
		return
	}
	if err := DB.Where("audit_id IN ?", ids).Delete(&ChanshuiAuditGroup{}).Error; err != nil {
		common.SysLog("failed to cleanup chanshui audit groups: " + err.Error())
	}
	if err := DB.Where("id IN ?", ids).Delete(&ChanshuiAudit{}).Error; err != nil {
		common.SysLog("failed to cleanup chanshui audits: " + err.Error())
	}
}
