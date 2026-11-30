package database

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
	"wempotexia-frontend/backend/repository"
)

func TestLegacyAndTimedBans(t *testing.T) {
	dsn := os.Getenv("WEMPOTEXIA_ACCOUNT_TEST_DSN")
	if dsn == "" {
		t.Skip("set WEMPOTEXIA_ACCOUNT_TEST_DSN to use a disposable MariaDB server")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = ""
	cfg.MultiStatements = true
	cfg.ParseTime = true
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	name := fmt.Sprintf("wempotexia_bans_test_%d", time.Now().UnixNano())
	legacy := name + "_legacy"
	exec("CREATE DATABASE " + name)
	defer db.Exec("DROP DATABASE " + name)
	exec("CREATE DATABASE " + legacy)
	defer db.Exec("DROP DATABASE " + legacy)
	exec("USE " + name)
	exec("SET time_zone = '+03:00'")
	exec(`CREATE TABLE users (id INT PRIMARY KEY, username VARCHAR(32), power INT NOT NULL);
		CREATE TABLE account_closures (user_id INT PRIMARY KEY);
		CREATE TABLE modhist (
			id INT AUTO_INCREMENT PRIMARY KEY, uid INT NOT NULL, admin_id INT NULL,
			action_type VARCHAR(64) NOT NULL, reason VARCHAR(500) NOT NULL, note TEXT NULL,
			status VARCHAR(16) NOT NULL, creation_date DATETIME NOT NULL, expires_at DATETIME NULL,
			FOREIGN KEY (uid) REFERENCES users(id), FOREIGN KEY (admin_id) REFERENCES users(id) ON DELETE SET NULL
		) ENGINE=InnoDB;
		INSERT INTO users VALUES (1, 'moderator', 2), (2, 'imported', 0), (3, 'permanent', 0),
			(4, 'expired', 0), (5, 'retracted', 0), (6, 'older', 0), (7, 'new', 0), (8, 'peer', 2),
			(9, 'closed', 0), (10, 'older_expired', 0), (11, 'legacy_timed', 0);
		INSERT INTO account_closures VALUES (9);
		INSERT INTO modhist VALUES (11, 2, 1, 'ban', 'Imported', NULL, 'retracted', '2026-01-01', '2036-01-01'),
			(12, 7, 1, 'warn', 'Unrelated record', NULL, 'active', '2026-01-01', NULL);`)
	exec(`CREATE TABLE ` + legacy + `.user_moderation (
			id INT PRIMARY KEY, user_id INT, admin_id INT, ban_reason VARCHAR(5000), ban_note VARCHAR(5000),
			status VARCHAR(16), creation_date TIMESTAMP, end_date TIMESTAMP
		);
		SET time_zone = '+00:00';
		INSERT INTO ` + legacy + `.user_moderation VALUES
			(11, 2, 1, 'Imported', NULL, 'active', '2026-01-01', '2036-01-01'),
			(12, 3, 99, 'Permanent', NULL, 'active', '2026-01-01', '2037-12-31'),
			(13, 4, 1, 'Expired', NULL, 'active', '2020-01-01', '2020-01-02'),
			(14, 5, 1, 'Retracted', NULL, 'inactive', '2026-01-01', '2036-01-01'),
			(15, 99, 1, 'Missing target', NULL, 'active', '2026-01-01', '2036-01-01'),
			(16, 11, 1, 'Legacy timed', NULL, 'active', UTC_TIMESTAMP(), UTC_TIMESTAMP() + INTERVAL 2 DAY);
		CREATE TABLE ` + legacy + `.bannedusers (uid INT, reason VARCHAR(500), ends VARCHAR(32), isover INT);
		INSERT INTO ` + legacy + `.bannedusers VALUES (6, 'Older table', 'permanent', 0),
			(6, 'Older table', 'permanent', 0), (7, 'Lifted', 'permanent', 1),
			(10, 'Expired older entry', '2020-01-02 12:00:00', 0);
		SET time_zone = '+03:00';`)
	exec("SET @legacy_bans_schema = ?", legacy)
	migration, err := os.ReadFile("../../migratebans.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(migration))
	accounts := repository.NewAccountRepository(db)
	if closed, ban, err := accounts.AccessStatus(6); closed || ban == nil || ban.Reason != "Older table" || ban.ExpiresAt.Valid || err != nil {
		t.Fatalf("expected a permanent ban from bannedusers: closed=%v ban=%+v err=%v", closed, ban, err)
	}
	if closed, ban, err := accounts.AccessStatus(11); closed || ban == nil || ban.Reason != "Legacy timed" || !ban.ExpiresAt.Valid || err != nil {
		t.Fatalf("expected an active timed legacy ban: closed=%v ban=%+v err=%v", closed, ban, err)
	}
	exec(`UPDATE modhist SET status = 'retracted' WHERE uid = 6 AND action_type = 'ban'`)
	exec(string(migration))

	var records int
	if err := db.QueryRow("SELECT COUNT(*) FROM modhist").Scan(&records); err != nil || records != 7 {
		t.Fatalf("expected seven distinct moderation records after rerun, got %d: %v", records, err)
	}
	for _, id := range []int{2, 4, 5, 6, 7, 10} {
		if closed, ban, err := accounts.AccessStatus(id); closed || ban != nil || err != nil {
			t.Fatalf("user %d should have access: closed=%v ban=%+v err=%v", id, closed, ban, err)
		}
	}
	if closed, ban, err := accounts.AccessStatus(3); closed || ban == nil || ban.Reason != "Permanent" || ban.ExpiresAt.Valid || err != nil {
		t.Fatalf("expected permanent ban: closed=%v ban=%+v err=%v", closed, ban, err)
	}
	if closed, _, err := accounts.AccessStatus(9); !closed || err != nil {
		t.Fatalf("account closure lost: closed=%v err=%v", closed, err)
	}

	ctx := context.Background()
	history := repository.NewModHistoryRepository(db)
	if err := history.Ban(ctx, 1, 8, "Equal rank", 1); !errors.Is(err, repository.ErrBanForbidden) {
		t.Fatalf("expected equal-rank ban rejection, got %v", err)
	}
	if err := history.Ban(ctx, 1, 7, "New ban", 2); err != nil {
		t.Fatal(err)
	}
	if err := history.Ban(ctx, 1, 7, "Duplicate", 1); !errors.Is(err, repository.ErrAlreadyBanned) {
		t.Fatalf("expected duplicate ban rejection, got %v", err)
	}
	_, ban, err := accounts.AccessStatus(7)
	if err != nil || ban == nil || ban.Reason != "New ban" || !ban.ExpiresAt.Valid {
		t.Fatalf("expected timed ban, got %+v: %v", ban, err)
	}
	if remaining := time.Until(ban.ExpiresAt.Time); remaining > 2*time.Hour || remaining < 2*time.Hour-time.Minute {
		t.Fatalf("expected two hours remaining, got %v", remaining)
	}
	exec("UPDATE modhist SET expires_at = UTC_TIMESTAMP() WHERE uid = 7 AND action_type = 'ban'")
	if _, ban, err := accounts.AccessStatus(7); ban != nil || err != nil {
		t.Fatalf("expired ban still in effect: %+v, %v", ban, err)
	}
	entries, err := history.GetByUserID(7)
	if err != nil || len(entries) != 2 || entries[0].Status != models.StatusExpired {
		t.Fatalf("expected expiration in moderation history, got %+v: %v", entries, err)
	}
	if err := history.Ban(ctx, 1, 7, "Second ban", 1); err != nil {
		t.Fatal(err)
	}
	entries, err = history.GetByUserID(7)
	if err != nil || len(entries) != 3 {
		t.Fatalf("expected a second moderation record for the new ban, got %d: %v", len(entries), err)
	}
	if err := history.RetractBan(entries[0].ID, 7); err != nil {
		t.Fatal(err)
	}
	if _, ban, err := accounts.AccessStatus(7); ban != nil || err != nil {
		t.Fatalf("lifted ban still in effect: %+v, %v", ban, err)
	}
}
