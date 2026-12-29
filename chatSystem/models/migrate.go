package models

import (
	"log"

	"gorm.io/gorm"
)

// AutoMigrate applies schema migrations for all ChatSystem models
func AutoMigrate(db *gorm.DB) error {
	log.Println("[ChatSystem] Running database auto-migration...")

	err := db.AutoMigrate(
		&ChatChannel{},
		&ChannelMember{},
		&CommunicationRecord{},
		&MessageReaction{},
	)
	if err != nil {
		log.Printf("[ChatSystem] Migration error: %v", err)
		return err
	}

	if err := createIndexes(db); err != nil {
		return err
	}

	// Full-text search index (PostgreSQL tsvector + GIN)
	if db.Dialector.Name() == "postgres" {
		if err := db.Exec(`
			CREATE INDEX IF NOT EXISTS idx_comm_content_text_fts
			ON communication_records
			USING GIN (to_tsvector('simple', content_text));
		`).Error; err != nil {
			log.Printf("[ChatSystem] Failed to create full-text search index: %v", err)
			return err
		}
	}

	log.Println("[ChatSystem] Database auto-migration completed successfully")
	return nil
}

func createIndexes(db *gorm.DB) error {
	return createIndexesWithExec(func(query string) error {
		return db.Exec(query).Error
	})
}

func createIndexesWithExec(execFn func(string) error) error {
	indexes := []struct {
		name string
		sql  string
	}{
		{
			name: "idx_message_user_emoji",
			sql: `
				CREATE UNIQUE INDEX IF NOT EXISTS idx_message_user_emoji
				ON message_reactions (message_id, user_id, emoji);
			`,
		},
		{
			name: "idx_channel_user",
			sql: `
				CREATE UNIQUE INDEX IF NOT EXISTS idx_channel_user
				ON channel_members (channel_id, user_id);
			`,
		},
		{
			name: "idx_chat_channels_dm_key",
			sql: `
				CREATE UNIQUE INDEX IF NOT EXISTS idx_chat_channels_dm_key
				ON chat_channels (dm_key)
				WHERE dm_key IS NOT NULL;
			`,
		},
		{
			name: "idx_comm_channel_pinned",
			sql: `
				CREATE INDEX IF NOT EXISTS idx_comm_channel_pinned
				ON communication_records (channel_id, is_pinned)
				WHERE is_pinned = true AND deleted = false;
			`,
		},
		{
			name: "idx_comm_channel_created",
			sql: `
				CREATE INDEX IF NOT EXISTS idx_comm_channel_created
				ON communication_records (channel_id, created_at DESC);
			`,
		},
	}

	for _, idx := range indexes {
		if err := execFn(idx.sql); err != nil {
			log.Printf("[ChatSystem] Failed to create index %s: %v", idx.name, err)
			return err
		}
	}
	return nil
}
