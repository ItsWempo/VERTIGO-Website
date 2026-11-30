package repository

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

func TestAccountPrivacyMySQL(t *testing.T) {
	dsn := os.Getenv("WEMPOTEXIA_ACCOUNT_TEST_DSN")
	if dsn == "" {
		t.Skip("set WEMPOTEXIA_ACCOUNT_TEST_DSN to use a disposable MySQL or MariaDB server")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = ""
	admin, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	name := fmt.Sprintf("wempotexia_account_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec("DROP DATABASE " + name); err != nil {
			t.Errorf("remove test database: %v", err)
		}
	}()
	cfg.DBName = name
	cfg.ParseTime = true
	cfg.MultiStatements = true
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, path := range []string{
		"../database/migrations/legacy/000_new_schema.sql", "../database/migrations/001_community_images.sql",
		"../database/migrations/002_forum_reply_quotes.sql", "../database/migrations/003_comments.sql",
		"../database/migrations/004_legacy_feed_reply_links.sql", "../database/migrations/005_account_closures.sql",
		"../database/migrations/006_account_closure_moderation.sql",
		"../database/migrations/007_messages.sql",
		"../database/migrations/008_group_messages.sql",
		"../database/migrations/009_archived_messages.sql",
	} {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(source)); err != nil {
			t.Fatalf("load %s: %v", path, err)
		}
	}

	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := db.Exec(statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users (id, username, displayname, mail, password, description, unikey, last_online, creation_date)
		VALUES (1, 'closed', 'Closed', 'owner@example.test', 'secret-hash', '', 'private-studio-key', NOW(), NOW()),
		       (2, 'other', 'Other', 'other@example.test', 'other-hash', '', 'other-key', NOW(), NOW())`)
	exec("INSERT INTO community_images (owner_id, name, content_type, content) VALUES (1, 'own', 'image/png', X'FF00'), (2, 'other', 'image/png', X'01')")
	exec("INSERT INTO games (id, name, creatorid) VALUES (1, 'Owned', 1), (2, 'Other game', 2)")
	exec("INSERT INTO comments (id, target_type, target_id, user_id, body) VALUES (1, 'game', 2, 1, 'own comment')")
	exec("INSERT INTO comments (id, target_type, target_id, user_id, parent_id, body) VALUES (2, 'game', 2, 2, 1, 'independent reply')")
	exec("INSERT INTO remember_tokens (uid, thash, exp) VALUES (1, 'remember-secret', NOW() + INTERVAL 1 DAY)")
	exec("INSERT INTO message_threads (id, user_low, user_high) VALUES (1, 1, 2)")
	exec(`INSERT INTO direct_messages (thread_id, sender_id, client_key, body, created_at)
		VALUES (1, 1, UNHEX(REPEAT('AA', 16)), 'sent message', UTC_TIMESTAMP(6)),
		       (1, 2, UNHEX(REPEAT('BB', 16)), 'received message', UTC_TIMESTAMP(6))`)
	exec(`INSERT INTO message_groups (id, name, created_by, client_key, created_at)
		VALUES (1, 'Shared group', 1, UNHEX(REPEAT('AA', 16)), UTC_TIMESTAMP(6)),
		       (2, 'Empty after closure', 1, UNHEX(REPEAT('BB', 16)), UTC_TIMESTAMP(6))`)
	exec("INSERT INTO message_group_members (group_id, user_id, slot) VALUES (1, 1, 1), (1, 2, 2), (2, 1, 1)")
	exec(`INSERT INTO group_messages (thread_id, sender_id, client_key, body, created_at)
		VALUES (1, 1, UNHEX(REPEAT('AA', 16)), 'group post by owner', UTC_TIMESTAMP(6)),
		       (1, 2, UNHEX(REPEAT('BB', 16)), 'group post by friend', UTC_TIMESTAMP(6))`)
	exec(`INSERT INTO archived_message_threads (id, title, created_at, updated_at)
		VALUES (1, 'Old chat', UTC_TIMESTAMP(), UTC_TIMESTAMP()),
		       (2, 'System notice', UTC_TIMESTAMP(), UTC_TIMESTAMP())`)
	exec("INSERT INTO archived_message_members (user_id, thread_id) VALUES (1, 1), (2, 1), (1, 2)")
	exec(`INSERT INTO archived_messages (id, thread_id, sender_id, is_system, body, created_at)
		VALUES (1, 1, 1, 0, 'archived by owner', UTC_TIMESTAMP()),
		       (2, 1, 2, 0, 'archived by friend', UTC_TIMESTAMP()),
		       (3, 2, NULL, 1, 'system message', UTC_TIMESTAMP())`)
	exec("INSERT INTO modhist (uid, admin_id, action_type, reason) VALUES (2, 1, 'warn', 'Other account warning')")
	exec("INSERT INTO shopitem (id, cid, name, description, originaltitle) VALUES (7, 1, 'Product', 'Details', 'Old title')")

	ctx := context.Background()
	messages := NewMessageRepository(db)
	inbox, err := messages.Inbox(ctx, 2)
	if err != nil || len(inbox.Archived) != 1 || inbox.Archived[0].Title != "Old chat" ||
		inbox.Archived[0].Latest.Body != "archived by friend" {
		t.Fatalf("incorrect archive list: %+v, %v", inbox.Archived, err)
	}
	if _, err := messages.ArchivedHistory(ctx, 2, 2, 0); !errors.Is(err, ErrMessageContact) {
		t.Fatalf("non-member archive access: %v", err)
	}
	archive, err := messages.ArchivedHistory(ctx, 1, 2, 0)
	if err != nil || len(archive.Messages) != 1 || archive.Messages[0].SenderName != "Wempotexia System" {
		t.Fatalf("incorrect system archive: %+v, %v", archive, err)
	}
	archive, err = messages.ArchivedHistory(ctx, 2, 1, 2)
	if err != nil || len(archive.Messages) != 1 || archive.Messages[0].Body != "archived by owner" {
		t.Fatalf("incorrect earlier archive messages: %+v, %v", archive, err)
	}
	repo := NewAccountRepository(db)
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	if err := repo.ExportAccount(ctx, 1, writer, func(files AccountFiles) error {
		if files.UserID != 1 || len(files.Entries) != 2 || files.Entries[0].ID != 1 || files.Entries[0].Kind != "game" {
			t.Fatalf("incorrect owned files: %+v", files)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(buffer.Bytes()), int64(buffer.Len()))
	if err != nil {
		t.Fatal(err)
	}
	entries := make(map[string][]byte)
	for _, file := range reader.File {
		source, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(source)
		source.Close()
		if err != nil || !json.Valid(data) {
			t.Fatalf("invalid JSON in %s: %v", file.Name, err)
		}
		entries[file.Name] = data
		for _, private := range []string{"secret-hash", "private-studio-key", "other@example.test", "remember-secret", "independent reply", "received message", "group post by friend", "archived by friend", "system message"} {
			if bytes.Contains(data, []byte(private)) {
				t.Fatalf("unexpected %q in %s", private, file.Name)
			}
		}
	}
	if !bytes.Contains(entries["account.json"], []byte("owner@example.test")) || !bytes.Contains(entries["community-images.json"], []byte("/wA=")) {
		t.Fatal("account or image missing from export")
	}
	if !bytes.Contains(entries["messages-sent.json"], []byte("sent message")) {
		t.Fatal("sent message missing from export")
	}
	if !bytes.Contains(entries["archived-messages-sent.json"], []byte("archived by owner")) {
		t.Fatal("sent archived message missing from export")
	}
	if !bytes.Contains(entries["message-groups.json"], []byte("Shared group")) ||
		!bytes.Contains(entries["group-messages-sent.json"], []byte("group post by owner")) {
		t.Fatal("group membership or sent group message missing from export")
	}

	closedAt := time.Now().UTC().Truncate(time.Microsecond)
	if err := repo.CloseAccount(ctx, 1, "secret-hash", closedAt); err != nil {
		t.Fatal(err)
	}
	if err := repo.CloseAccount(ctx, 1, "secret-hash", closedAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if closing, err := repo.IsClosing(1); err != nil || !closing {
		t.Fatalf("account was not closed: %t, %v", closing, err)
	}
	count := func(query string, expected int) {
		t.Helper()
		var actual int
		if err := db.QueryRow(query).Scan(&actual); err != nil || actual != expected {
			t.Fatalf("%s = %d, want %d (error %v)", query, actual, expected, err)
		}
	}
	count("SELECT COUNT(*) FROM remember_tokens WHERE uid = 1", 0)
	if err := repo.EraseClosedAccountMessages(ctx, closedAt); err != nil {
		t.Fatal(err)
	}
	count("SELECT COUNT(*) FROM direct_messages WHERE sender_id = 1", 0)
	count("SELECT COUNT(*) FROM direct_messages WHERE sender_id = 2", 1)
	count("SELECT COUNT(*) FROM group_messages WHERE sender_id = 1", 0)
	count("SELECT COUNT(*) FROM group_messages WHERE sender_id = 2", 1)
	count("SELECT COUNT(*) FROM archived_messages WHERE sender_id = 1", 0)
	count("SELECT COUNT(*) FROM archived_messages WHERE sender_id = 2", 1)
	if err := repo.ExportAccount(ctx, 1, zip.NewWriter(io.Discard), func(AccountFiles) error { return nil }); !errors.Is(err, ErrAccountUnavailable) {
		t.Fatalf("closed account export: %v", err)
	}
	if ids, err := repo.DueAccounts(ctx, closedAt.Add(-time.Microsecond)); err != nil || len(ids) != 0 {
		t.Fatalf("account became due early: %v, %v", ids, err)
	}
	if ids, err := repo.DueAccounts(ctx, closedAt); err != nil || len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("account not due at deadline: %v, %v", ids, err)
	}
	fileError := errors.New("temporary file removal failure")
	if err := repo.PurgeAccount(ctx, 1, closedAt, func(AccountFiles) error { return fileError }); !errors.Is(err, fileError) {
		t.Fatalf("expected file failure, got %v", err)
	}
	count("SELECT COUNT(*) FROM users", 2)
	count("SELECT COUNT(*) FROM account_closures", 1)
	if err := repo.PurgeAccount(ctx, 1, closedAt, func(AccountFiles) error { return nil }); err != nil {
		t.Fatal(err)
	}
	count("SELECT COUNT(*) FROM users WHERE id = 1", 0)
	count("SELECT COUNT(*) FROM account_closures", 0)
	count("SELECT COUNT(*) FROM message_threads", 0)
	count("SELECT COUNT(*) FROM direct_messages", 0)
	count("SELECT COUNT(*) FROM message_groups WHERE id = 1 AND created_by IS NULL", 1)
	count("SELECT COUNT(*) FROM message_groups WHERE id = 2", 0)
	count("SELECT COUNT(*) FROM message_group_members WHERE group_id = 1 AND user_id = 2", 1)
	count("SELECT COUNT(*) FROM archived_message_members WHERE thread_id = 1 AND user_id = 2", 1)
	count("SELECT COUNT(*) FROM archived_message_threads WHERE id = 2", 0)
	count("SELECT COUNT(*) FROM community_images WHERE owner_id = 2", 1)
	count("SELECT COUNT(*) FROM comments WHERE id = 2 AND parent_id IS NULL", 1)
	count("SELECT COUNT(*) FROM games WHERE id = 2", 1)
	count("SELECT COUNT(*) FROM shopitem WHERE id = 7 AND cid = 0 AND deleted = 1 AND name = '' AND description IS NULL AND originaltitle IS NULL", 1)
	count("SELECT COUNT(*) FROM modhist WHERE uid = 2 AND admin_id IS NULL", 1)
	if history, err := NewModHistoryRepository(db).GetByUserID(2); err != nil || len(history) != 1 || history[0].AdminID != 0 {
		t.Fatalf("read preserved moderation history: %v, %v", history, err)
	}
}
