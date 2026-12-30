package models

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestTemporaryChannelSchema(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&ChatChannel{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}

	for _, col := range []string{"application_id", "ended_at", "ended_by"} {
		if !db.Migrator().HasColumn(&ChatChannel{}, col) {
			t.Fatalf("expected column %s", col)
		}
	}

	appID := uuid.New()
	first := ChatChannel{ID: "temp-1", Type: ChannelTypeTemporary, Name: "x", ApplicationID: &appID}
	if err := db.Create(&first).Error; err != nil {
		t.Fatalf("create first channel: %v", err)
	}
	second := ChatChannel{ID: "temp-2", Type: ChannelTypeTemporary, Name: "y", ApplicationID: &appID}
	if err := db.Create(&second).Error; err == nil {
		t.Fatal("expected unique application_id violation")
	}
}
