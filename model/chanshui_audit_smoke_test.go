package model

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// 临时 smoke：验证 ListChanshuiModelCards 聚合查询在 SQLite 上可跑、结果正确。
func TestListChanshuiModelCardsSmoke(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	defer sqlDB.Close()
	previousDB := DB
	previousGroupCol := commonGroupCol
	DB = db
	// initCol 依赖 chooseDB；这里直接按 SQLite 路径设置列引用。
	commonGroupCol = "`group`"
	t.Cleanup(func() {
		DB = previousDB
		commonGroupCol = previousGroupCol
	})
	if err := db.AutoMigrate(&ChanshuiAudit{}, &ChanshuiAuditGroup{}); err != nil {
		t.Fatal(err)
	}

	mustInsert := func(a *ChanshuiAudit) {
		if err := InsertChanshuiAudit(a); err != nil {
			t.Fatal(err)
		}
	}
	mustInsert(&ChanshuiAudit{ChannelId: 1, Model: "gpt-4o", Status: "done", TotalScore: 88, Groups: []string{"default", "vip"}})
	mustInsert(&ChanshuiAudit{ChannelId: 2, Model: "gpt-4o", Status: "done", TotalScore: 55, Groups: []string{"default"}})
	mustInsert(&ChanshuiAudit{ChannelId: 1, Model: "claude-x", Status: "running", Groups: []string{"default"}})
	mustInsert(&ChanshuiAudit{ChannelId: 1, Model: "zero-model", Status: "partial", TotalScore: 0, Groups: []string{"vip"}})

	cards, err := ListChanshuiModelCards()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		t.Logf("group=%s model=%s latest=%.0f best=%.0f count=%d", c.Group, c.Model, c.LatestScore, c.BestScore, c.AuditCount)
	}
	if len(cards) != 3 {
		t.Fatalf("want 3 cards (gpt-4o/default, gpt-4o/vip, zero-model/vip), got %d", len(cards))
	}
	byKey := map[string]ChanshuiModelCard{}
	for _, c := range cards {
		byKey[c.Group+"/"+c.Model] = c
	}
	c1 := byKey["default/gpt-4o"]
	if c1.AuditCount != 2 || c1.BestScore != 88 || c1.LatestScore != 55 {
		t.Fatalf("default/gpt-4o wrong: %+v", c1)
	}
	if byKey["vip/gpt-4o"].LatestScore != 88 {
		t.Fatalf("vip/gpt-4o wrong: %+v", byKey["vip/gpt-4o"])
	}
	if byKey["vip/zero-model"].LatestScore != 0 || byKey["vip/zero-model"].BestScore != 0 {
		t.Fatalf("vip/zero-model wrong: %+v", byKey["vip/zero-model"])
	}
	if _, ok := byKey["default/claude-x"]; ok {
		t.Fatal("running audit leaked into cards")
	}
}
