package repository

import (
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

func TestChangeUsernameReclaimsOwnHistoryMySQL(t *testing.T) {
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

	cfg.DBName = fmt.Sprintf("wempotexia_username_test_%d", time.Now().UnixNano())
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
	execImageTestSQL(t, db, `CREATE TABLE users (
		id INT PRIMARY KEY, username VARCHAR(25) NOT NULL UNIQUE, bucks INT NOT NULL
	) ENGINE=InnoDB;
	CREATE TABLE oldusernames (
		uid INT NOT NULL, ousername VARCHAR(25) NOT NULL UNIQUE,
			 creation_date DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	) ENGINE=InnoDB;
	INSERT INTO users VALUES (1, 'alice', 400), (2, 'bob', 400);
	INSERT INTO oldusernames VALUES
	(1, 'aliceold', NOW() - INTERVAL 4 DAY),
			 (1, 'bob', NOW() - INTERVAL 4 DAY),
			 (2, 'bobold', NOW() - INTERVAL 4 DAY);`)

	repo := NewUserRepository(db)
	for _, username := range []string{"bobold", "bob"} {
		if err := repo.ChangeUsername(1, "alice", username, 100); err == nil || err.Error() != "Username is already taken" {
			t.Fatalf("change to %q: expected username taken, got %v", username, err)
		}
	}
	if err := repo.ChangeUsername(1, "alice", "aliceold", 100); err != nil {
		t.Fatalf("reclaim previous username: %v", err)
	}
	if err := repo.ChangeUsername(1, "aliceold", "alice", 100); err != nil {
		t.Fatalf("change away from reclaimed username: %v", err)
	}
	if err := repo.ChangeUsername(1, "alice", "aliceold", 100); err == nil || err.Error() != "You can only change your username 2 times every 3 days" {
		t.Fatalf("third change: expected rate limit, got %v", err)
	}
	var username string
	var balance int
	if err := db.QueryRow("SELECT username, bucks FROM users WHERE id = 1").Scan(&username, &balance); err != nil {
		t.Fatal(err)
	}
	if username != "alice" || balance != 200 {
		t.Fatalf("expected alice with 200 Vertices, got %s with %d", username, balance)
	}
}
