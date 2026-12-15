package service

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	sqlite3 "github.com/mattn/go-sqlite3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/database/postgres"
	guildhalldto "techguild-backend/modules/guildhall/dto"
	"techguild-backend/models"
	"gorm.io/gorm/clause"
)

// guildhallTestDialector fixes up identifier quoting for the test database.
// sqlite's dialector backtick-quotes column names, so an already-quoted column
// passed to Group(`"option"`) becomes `"option"` (a name containing quotes) and
// fails; stripping the quotes restores the intended column.
type guildhallTestDialector struct {
	sqlite.Dialector
}

func (d guildhallTestDialector) QuoteTo(w clause.Writer, str string) {
	str = strings.Trim(str, `"`)
	w.WriteByte('`')
	w.WriteString(strings.ReplaceAll(str, "`", "``"))
	w.WriteByte('`')
}

func setupGuildhallTestDB(t *testing.T) {
	t.Helper()

	// The reaction summary query uses Postgres' BOOL_OR, which SQLite lacks.
	// Register a compatible scalar so the guildhall service can run against the
	// in-memory test database.
	driver := "guildhall_sqlite_" + uuid.NewString()
	sql.Register(driver, &sqlite3.SQLiteDriver{
		ConnectHook: func(conn *sqlite3.SQLiteConn) error {
			return conn.RegisterFunc("BOOL_OR", func(v int64) int64 {
				if v != 0 {
					return 1
				}
				return 0
			}, true)
		},
	})

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(guildhallTestDialector{Dialector: sqlite.Dialector{DriverName: driver, DSN: dsn}}, &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(
		&models.User{},
		&models.GuildhallPost{},
		&models.GuildhallVote{},
		&models.GuildhallReaction{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func guildhallTestUser(t *testing.T, tag string) models.User {
	t.Helper()
	u := models.User{
		FirstName:     tag,
		Email:         tag + "-" + uuid.NewString() + "@example.com",
		Status:        models.StatusActive,
		EmailVerified: true,
	}
	if err := postgres.DB.Create(&u).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return u
}

func guildhallTestPoll(t *testing.T, authorID uuid.UUID, options []string) models.GuildhallPost {
	t.Helper()
	opts := make([]any, 0, len(options))
	for _, o := range options {
		opts = append(opts, o)
	}
	details, err := json.Marshal(map[string]any{"options": opts})
	if err != nil {
		t.Fatalf("marshal poll details: %v", err)
	}
	p := models.GuildhallPost{
		AuthorID: authorID,
		Type:     models.GuildhallPostPoll,
		Content:  "poll",
		Details:  details,
	}
	if err := postgres.DB.Create(&p).Error; err != nil {
		t.Fatalf("seed poll: %v", err)
	}
	return p
}

func guildhallPostOptions(t *testing.T, postID uuid.UUID) []string {
	t.Helper()
	var p models.GuildhallPost
	if err := postgres.DB.First(&p, "id = ?", postID).Error; err != nil {
		t.Fatalf("reload post: %v", err)
	}
	options, err := guildhallPollOptions(p.Details)
	if err != nil {
		t.Fatalf("parse post options: %v", err)
	}
	return options
}

func guildhallOrphanedVotes(t *testing.T, postID uuid.UUID, options []string) int64 {
	t.Helper()
	var orphaned int64
	if err := postgres.DB.Model(&models.GuildhallVote{}).
		Where("post_id = ? AND option NOT IN ?", postID, options).
		Count(&orphaned).Error; err != nil {
		t.Fatalf("count orphaned votes: %v", err)
	}
	return orphaned
}

// #1: a vote that lands between the poll-options check and the post write must
// never be left pointing at a removed option. The vote is injected from the
// update callback — the same TOCTOU window a concurrent voter would hit.
func TestUpdatePost_VoteDuringEdit_DoesNotOrphanVote(t *testing.T) {
	setupGuildhallTestDB(t)
	svc := NewGuildhallService()

	author := guildhallTestUser(t, "author")
	post := guildhallTestPoll(t, author.ID, []string{"A", "B"})

	cbName := "guild101_inject_vote_" + uuid.NewString()
	postgres.DB.Callback().Update().Before("gorm:update").Register(cbName, func(tx *gorm.DB) {
		if tx.Statement.Table != "guildhall_posts" {
			return
		}
		vote := models.GuildhallVote{PostID: post.ID, UserID: uuid.New(), Option: "A"}
		if err := tx.Session(&gorm.Session{NewDB: true}).Create(&vote).Error; err != nil {
			tx.AddError(err)
		}
	})
	t.Cleanup(func() { postgres.DB.Callback().Update().Remove(cbName) })

	changed := map[string]any{"options": []any{"C", "D"}}
	_, err := svc.UpdatePost(author.ID.String(), post.ID.String(),
		guildhalldto.UpdateGuildhallPostBody{Details: &changed})

	options := guildhallPostOptions(t, post.ID)
	if orphaned := guildhallOrphanedVotes(t, post.ID, options); orphaned != 0 {
		t.Fatalf("edit orphaned %d vote(s) for removed options (post options now %v, err=%v)",
			orphaned, options, err)
	}
}

// #2: a vote for an option that no longer exists is rejected with the existing
// invalid-option error and no vote row is written.
func TestCastPollVote_OptionNoLongerExists_RejectedNoRow(t *testing.T) {
	setupGuildhallTestDB(t)
	svc := NewGuildhallService()

	author := guildhallTestUser(t, "author2")
	voter := guildhallTestUser(t, "voter2")
	post := guildhallTestPoll(t, author.ID, []string{"A", "B"})

	// The options are replaced (as a concurrent edit would): "A" is gone.
	changed := map[string]any{"options": []any{"C", "D"}}
	if _, err := svc.UpdatePost(author.ID.String(), post.ID.String(),
		guildhalldto.UpdateGuildhallPostBody{Details: &changed}); err != nil {
		t.Fatalf("edit options: %v", err)
	}

	_, err := svc.CastPollVote(voter.ID.String(), post.ID.String(),
		guildhalldto.CastGuildhallVoteBody{Option: "A"})
	if !errors.Is(err, apperrors.ErrGuildhallInvalidPoll) {
		t.Fatalf("vote for a removed option must return invalid-option, got %v", err)
	}

	var votes int64
	if err := postgres.DB.Model(&models.GuildhallVote{}).
		Where("post_id = ?", post.ID).Count(&votes).Error; err != nil {
		t.Fatalf("count votes: %v", err)
	}
	if votes != 0 {
		t.Fatalf("no vote row must be written for a removed option, got %d", votes)
	}
}

// #3: happy paths unchanged — edit with no votes succeeds, vote with no edit
// succeeds and can change option (upsert), edit after votes is rejected.
func TestGuildhallPoll_HappyPaths(t *testing.T) {
	setupGuildhallTestDB(t)
	svc := NewGuildhallService()

	author := guildhallTestUser(t, "author3")
	voter := guildhallTestUser(t, "voter3")
	post := guildhallTestPoll(t, author.ID, []string{"A", "B"})

	// Edit with no votes yet.
	first := map[string]any{"options": []any{"C", "D"}}
	if _, err := svc.UpdatePost(author.ID.String(), post.ID.String(),
		guildhalldto.UpdateGuildhallPostBody{Details: &first}); err != nil {
		t.Fatalf("edit with no votes must succeed: %v", err)
	}

	// Vote with no concurrent edit.
	res, err := svc.CastPollVote(voter.ID.String(), post.ID.String(),
		guildhalldto.CastGuildhallVoteBody{Option: " C "})
	if err != nil {
		t.Fatalf("cast vote must succeed: %v", err)
	}
	if res.UserVote != "C" || res.TotalVotes != 1 {
		t.Fatalf("unexpected vote result: user_vote=%q total=%d", res.UserVote, res.TotalVotes)
	}

	// Change the vote (upsert) — still exactly one row.
	res, err = svc.CastPollVote(voter.ID.String(), post.ID.String(),
		guildhalldto.CastGuildhallVoteBody{Option: "D"})
	if err != nil {
		t.Fatalf("changing a vote must succeed: %v", err)
	}
	if res.UserVote != "D" {
		t.Fatalf("changed vote user_vote=%q, want D", res.UserVote)
	}
	var votes int64
	postgres.DB.Model(&models.GuildhallVote{}).Where("post_id = ?", post.ID).Count(&votes)
	if votes != 1 {
		t.Fatalf("changing a vote must not add a row, got %d", votes)
	}

	// Edit after a vote is locked.
	locked := map[string]any{"options": []any{"E", "F"}}
	_, err = svc.UpdatePost(author.ID.String(), post.ID.String(),
		guildhalldto.UpdateGuildhallPostBody{Details: &locked})
	if !errors.Is(err, apperrors.ErrGuildhallPollOptionsLocked) {
		t.Fatalf("edit after votes must be rejected with locked error, got %v", err)
	}
	if options := guildhallPostOptions(t, post.ID); len(options) != 2 || options[0] != "C" {
		t.Fatalf("options must be unchanged after a rejected edit, got %v", options)
	}
}

// #1/#2 end-to-end: a voter and an editor running concurrently must never leave
// a vote pointing at an option the post no longer offers.
func TestGuildhallPoll_ConcurrentVoteAndEdit_NoOrphan(t *testing.T) {
	setupGuildhallTestDB(t)
	svc := NewGuildhallService()

	author := guildhallTestUser(t, "author4")
	voter := guildhallTestUser(t, "voter4")

	for i := 0; i < 40; i++ {
		post := guildhallTestPoll(t, author.ID, []string{"A", "B"})

		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, _ = svc.CastPollVote(voter.ID.String(), post.ID.String(),
				guildhalldto.CastGuildhallVoteBody{Option: "A"})
		}()
		go func() {
			defer wg.Done()
			<-start
			changed := map[string]any{"options": []any{"C", "D"}}
			_, _ = svc.UpdatePost(author.ID.String(), post.ID.String(),
				guildhalldto.UpdateGuildhallPostBody{Details: &changed})
		}()
		close(start)
		wg.Wait()

		options := guildhallPostOptions(t, post.ID)
		if orphaned := guildhallOrphanedVotes(t, post.ID, options); orphaned != 0 {
			t.Fatalf("iteration %d: %d orphaned vote(s) for removed options (post options %v)",
				i, orphaned, options)
		}
	}
}
