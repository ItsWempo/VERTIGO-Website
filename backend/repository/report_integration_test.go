package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"wempotexia-frontend/backend/models"
)

func TestReportsMySQL(t *testing.T) {
	dsn := os.Getenv("WEMPOTEXIA_REPORT_TEST_DSN")
	if dsn == "" {
		t.Skip("set WEMPOTEXIA_REPORT_TEST_DSN to a disposable MariaDB server")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = ""
	server, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	name := fmt.Sprintf("wempotexia_report_test_%d", time.Now().UnixNano())
	if _, err := server.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := server.Exec("DROP DATABASE " + name); err != nil {
			t.Errorf("remove test database: %v", err)
		}
	}()
	cfg.DBName = name
	cfg.MultiStatements = true
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := db.Exec(statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{
		"../database/migrations/legacy/000_new_schema.sql", "../database/migrations/001_community_images.sql",
		"../database/migrations/003_comments.sql", "../database/migrations/007_messages.sql",
		"../database/migrations/008_group_messages.sql", "../database/migrations/009_archived_messages.sql",
		"../database/migrations/011_reports.sql",
	} {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(source))
	}
	exec(`INSERT INTO users (id, username, displayname, mail, password, description, unikey, power, last_online, creation_date)
		VALUES (1, 'reporter', 'Reporter', 'one@example.test', '', '', 'key1', 0, NOW(), NOW()),
		(2, 'author', 'Author', 'two@example.test', '', '', 'key2', 0, NOW(), NOW()),
		(3, 'outsider', 'Outsider', 'three@example.test', '', '', 'key3', 0, NOW(), NOW()),
		(4, 'staff', 'Staff', 'four@example.test', '', '', 'key4', 2, NOW(), NOW())`)
	exec("INSERT INTO friends (uid, fid, state) VALUES (1, 2, 'accepted')")
	exec("INSERT INTO feed (id, user_id, status) VALUES (1, 2, 'Worldwide post')")
	exec("INSERT INTO ffeed (id, userid, status) VALUES (1, 2, '')")
	exec("INSERT INTO community_images (id, owner_id, content_type, content, approved) VALUES (1, 2, 'image/png', X'AB', 1), (2, 2, 'image/png', X'CD', 0)")
	exec("INSERT INTO feed_images (id, feed_id, feed_type, image_id) VALUES (10, 1, 'friends', 1), (11, 1, 'worldwide', 1), (12, 1, 'friends', 2)")
	exec("INSERT INTO message_threads (id, user_low, user_high) VALUES (1, 1, 2)")
	exec("INSERT INTO direct_messages (id, thread_id, sender_id, client_key, body, created_at) VALUES (1, 1, 2, UNHEX(REPEAT('00', 16)), 'Private message', UTC_TIMESTAMP())")
	exec("INSERT INTO message_groups (id, name, created_by, client_key, created_at) VALUES (1, 'Group', 2, UNHEX(REPEAT('00', 16)), UTC_TIMESTAMP())")
	exec("INSERT INTO message_group_members (group_id, user_id, slot) VALUES (1, 1, 1), (1, 2, 2)")
	exec("INSERT INTO group_messages (id, thread_id, sender_id, client_key, body, created_at) VALUES (1, 1, 2, UNHEX(REPEAT('00', 16)), 'Group message', UTC_TIMESTAMP())")
	exec("INSERT INTO archived_message_threads (id, title, created_at, updated_at) VALUES (1, 'Archive', UTC_TIMESTAMP(), UTC_TIMESTAMP())")
	exec("INSERT INTO archived_message_members (user_id, thread_id) VALUES (1, 1), (2, 1)")
	exec("INSERT INTO archived_messages (id, thread_id, sender_id, is_system, body, created_at) VALUES (1, 1, 2, FALSE, 'Archived message', UTC_TIMESTAMP())")
	exec("INSERT INTO shop (id, name, type, creator_id) VALUES (1, 'Item', 'hat', 2)")
	exec("INSERT INTO games (id, name, creatorid, private) VALUES (1, 'Private game', 2, TRUE)")
	exec("INSERT INTO comments (id, target_type, target_id, user_id, body) VALUES (1, 'shop', 1, 2, 'Item comment'), (2, 'game', 1, 2, 'Private comment')")

	ctx := context.Background()
	repo := NewReportRepository(db)
	for _, target := range []string{"item", "comment"} {
		if _, err := findReportTarget(ctx, db, target, 1, 1); err != nil {
			t.Fatalf("viewing classic shop %s: %v", target, err)
		}
	}
	if err := repo.Submit(ctx, 1, "comment", 2, "Spam", ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("reporting a private game comment: %v", err)
	}
	for _, target := range []string{"friends-feed", "message", "group-message", "archived-message"} {
		if err := repo.Submit(ctx, 3, target, 1, "Spam", ""); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("outsider reporting %s: %v", target, err)
		}
		if err := repo.Submit(ctx, 2, target, 1, "Spam", ""); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("author reporting own %s: %v", target, err)
		}
		if _, err := findReportTarget(ctx, db, target, 1, 1); err != nil {
			t.Fatalf("member viewing %s: %v", target, err)
		}
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			results <- repo.Submit(ctx, 1, "friends-feed", 1, "Spam", "Image")
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Submit(ctx, 1, "message", 1, "Spam", ""); !errors.Is(err, ErrReportCooldown) {
		t.Fatalf("report cooldown: %v", err)
	}
	pending, err := repo.List(ctx, "pending", 0, 25)
	if err != nil || len(pending) != 1 || pending[0].Details != "Image" {
		t.Fatalf("pending reports: %+v, %v", pending, err)
	}
	reportID := pending[0].ID
	ids, err := repo.FeedImageIDs(ctx, reportID)
	if err != nil || len(ids) != 1 || ids[0] != 10 {
		t.Fatalf("reported images: %v, %v", ids, err)
	}
	for _, unrelated := range []int64{11, 12} {
		if _, err := repo.FeedImage(ctx, reportID, unrelated); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("unrelated or unapproved image %d: %v", unrelated, err)
		}
	}
	staff := &models.User{ID: 4, Power: models.PowerModerator}
	trainee := &models.User{ID: 4, Power: models.PowerTrainee}
	if err := repo.Resolve(ctx, reportID, trainee, "remove"); !errors.Is(err, ErrReportAction) {
		t.Fatalf("trainee removal: %v", err)
	}
	for _, action := range []string{"dismiss", "reopen", "remove"} {
		if err := repo.Resolve(ctx, reportID, staff, action); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	if err := repo.Resolve(ctx, reportID, staff, "remove"); !errors.Is(err, ErrReportChanged) {
		t.Fatalf("stale action: %v", err)
	}
	reviewed, err := repo.List(ctx, "reviewed", 0, 25)
	if err != nil || len(reviewed) != 1 || reviewed[0].Reviewer != "staff" {
		t.Fatalf("reviewed reports: %+v, %v", reviewed, err)
	}
	if _, err := findReportTarget(ctx, db, "friends-feed", 1, 1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("removed post visible: %v", err)
	}
	if _, err := findReportTarget(ctx, db, "feed", 1, 1); err != nil {
		t.Fatalf("unrelated worldwide post hidden: %v", err)
	}
}
