package database

import (
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

func TestAccountClosureMigrationModeratorConstraints(t *testing.T) {
	dsn := os.Getenv("WEMPOTEXIA_ACCOUNT_TEST_DSN")
	if dsn == "" {
		t.Skip("set WEMPOTEXIA_ACCOUNT_TEST_DSN to use a disposable MySQL or MariaDB server")
	}
	migration, err := os.ReadFile("migrations/006_account_closure_moderation.sql")
	if os.IsNotExist(err) {
		t.Skip("migration SQL is unavailable")
	}
	if err != nil {
		t.Fatal(err)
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

	for _, tt := range []struct {
		name        string
		constraint  string
		orphanValue string
		nullable    bool
	}{
		{name: "missing key", orphanValue: ", (2, 2, 99)"},
		{name: "renamed cascade key", constraint: ", CONSTRAINT existing_moderator_fk FOREIGN KEY (admin_id) REFERENCES users (id) ON DELETE CASCADE"},
		{name: "existing set null key", nullable: true, constraint: ", CONSTRAINT existing_optional_fk FOREIGN KEY (admin_id) REFERENCES users (id) ON DELETE SET NULL"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			name := fmt.Sprintf("wempotexia_moderator_test_%d", time.Now().UnixNano())
			if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := admin.Exec("DROP DATABASE " + name); err != nil {
					t.Errorf("remove test database: %v", err)
				}
			})

			fixtureConfig := *cfg
			fixtureConfig.DBName = name
			fixtureConfig.MultiStatements = true
			fixture, err := sql.Open("mysql", fixtureConfig.FormatDSN())
			if err != nil {
				t.Fatal(err)
			}
			defer fixture.Close()
			adminColumn := "admin_id INT NOT NULL"
			if tt.nullable {
				adminColumn = "admin_id INT NULL"
			}
			for _, statement := range []string{
				"CREATE TABLE users (id INT NOT NULL PRIMARY KEY) ENGINE=InnoDB",
				"CREATE TABLE modhist (id INT PRIMARY KEY, uid INT NOT NULL, " + adminColumn + ", " +
					"CONSTRAINT moderation_target_fk FOREIGN KEY (uid) REFERENCES users (id) ON DELETE CASCADE" + tt.constraint + ") ENGINE=InnoDB",
				"INSERT INTO users VALUES (1), (2)",
				"INSERT INTO modhist VALUES (1, 2, 1)" + tt.orphanValue,
			} {
				if _, err := fixture.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}

			if _, err := fixture.Exec(string(migration)); err != nil {
				t.Fatal(err)
			}
			if _, err := fixture.Exec(string(migration)); err != nil {
				t.Fatalf("rerun migration: %v", err)
			}

			if _, err := fixture.Exec("DELETE FROM users WHERE id = 1"); err != nil {
				t.Fatal(err)
			}
			var target int
			var moderator sql.NullInt64
			if err := fixture.QueryRow("SELECT uid, admin_id FROM modhist WHERE id = 1").Scan(&target, &moderator); err != nil || target != 2 || moderator.Valid {
				t.Fatalf("moderation record after moderator deletion: target=%d moderator=%v error=%v", target, moderator, err)
			}
			if tt.orphanValue != "" {
				if err := fixture.QueryRow("SELECT admin_id FROM modhist WHERE id = 2").Scan(&moderator); err != nil || moderator.Valid {
					t.Fatalf("orphaned moderator reference: %v, %v", moderator, err)
				}
			}
			if _, err := fixture.Exec("DELETE FROM users WHERE id = 2"); err != nil {
				t.Fatal(err)
			}
			var remaining int
			if err := fixture.QueryRow("SELECT COUNT(*) FROM modhist").Scan(&remaining); err != nil || remaining != 0 {
				t.Fatalf("target foreign key changed: remaining=%d error=%v", remaining, err)
			}
		})
	}
}
