package repository

import (
	"database/sql"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

func TestDailyRewardsMySQL(t *testing.T) {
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
	cfg.DBName = fmt.Sprintf("vertigo_reward_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + cfg.DBName); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec("DROP DATABASE " + cfg.DBName); err != nil {
			t.Errorf("remove test database: %v", err)
		}
	}()
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	execImageTestSQL(t, db, `CREATE TABLE users (id INT PRIMARY KEY, bits INT NOT NULL, bucks INT NOT NULL) ENGINE=InnoDB;
		INSERT INTO users VALUES (1, 250, 100), (2, 0, 0);`)
	for _, name := range []string{"010_daily_rewards.sql", "013_daily_reward_notices.sql"} {
		migration, err := os.ReadFile("../database/migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		execImageTestSQL(t, db, string(migration))
	}

	const tickets, vertices = 30, 15
	repo := NewUserRepository(db)
	var requests sync.WaitGroup
	var notices atomic.Int32
	requests.Go(func() {
		if _, err := repo.AwardDailyRewards(t.Context(), tickets, vertices); err != nil {
			t.Error(err)
		}
	})
	for range 12 {
		requests.Go(func() {
			bits, bucks, claimed, err := repo.ClaimDailyRewardNotice(t.Context(), 1, tickets, vertices)
			if err != nil {
				t.Error(err)
			}
			if claimed {
				notices.Add(1)
				if bits != 280 || bucks != 115 {
					t.Errorf("claimed balance: %d Tickets, %d Vertices", bits, bucks)
				}
			}
		})
	}
	requests.Wait()
	if got := notices.Load(); got != 1 {
		t.Fatalf("claimed %d notices, want 1", got)
	}

	check := func(id, wantBits, wantBucks int) {
		t.Helper()
		var bits, bucks int
		var credited bool
		err := db.QueryRow(`SELECT bits, bucks, last_daily_reward = UTC_DATE() FROM users WHERE id = ?`, id).Scan(&bits, &bucks, &credited)
		if err != nil || bits != wantBits || bucks != wantBucks || !credited {
			t.Fatalf("user %d: bits=%d bucks=%d credited=%t, error=%v", id, bits, bucks, credited, err)
		}
	}
	check(1, 280, 115)
	check(2, 30, 15)

	bits, bucks, claimed, err := repo.ClaimDailyRewardNotice(t.Context(), 2, tickets, vertices)
	if err != nil || !claimed || bits != 30 || bucks != 15 {
		t.Fatalf("claim after worker: bits=%d bucks=%d claimed=%t, error=%v", bits, bucks, claimed, err)
	}

	execImageTestSQL(t, db, `UPDATE users SET last_daily_reward = UTC_DATE() - INTERVAL 1 DAY,
		last_daily_reward_notice = UTC_DATE() - INTERVAL 1 DAY WHERE id = 1`)
	pending, err := repo.DailyRewardNoticePending(t.Context(), 1)
	if err != nil || !pending {
		t.Fatalf("next day's reward pending=%t, error=%v", pending, err)
	}
	bits, bucks, claimed, err = repo.ClaimDailyRewardNotice(t.Context(), 1, tickets, vertices)
	if err != nil || !claimed || bits != 310 || bucks != 130 {
		t.Fatalf("claim before worker: bits=%d bucks=%d claimed=%t, error=%v", bits, bucks, claimed, err)
	}
	if changed, err := repo.AwardDailyRewards(t.Context(), tickets, vertices); err != nil || changed != 0 {
		t.Fatalf("worker awarded %d already credited rewards, error=%v", changed, err)
	}
	check(1, 310, 130)
	check(2, 30, 15)
}
