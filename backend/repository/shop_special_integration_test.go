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
	"github.com/joho/godotenv"
	"wempotexia-frontend/backend/models"
)

func TestSpecialItemLifecycleMySQL(t *testing.T) {
	if os.Getenv("VERTIGO_TEST_MYSQL") != "1" {
		t.Skip("set VERTIGO_TEST_MYSQL=1 to run the MySQL integration test")
	}
	if err := godotenv.Load("../../.env"); err != nil {
		t.Fatal(err)
	}
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.Net = os.Getenv("DB_USER"), os.Getenv("DB_PASS"), "tcp"
	cfg.Addr = os.Getenv("DB_HOST") + ":" + os.Getenv("DB_PORT")
	cfg.ParseTime = true
	cfg.MultiStatements = true
	admin, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	cfg.DBName = fmt.Sprintf("vertigo_special_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + cfg.DBName); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec("DROP DATABASE " + cfg.DBName); err != nil {
			t.Error(err)
		}
	}()
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, path := range []string{
		"../database/migrations/legacy/000_new_schema.sql",
		"../database/migrations/005_account_closures.sql",
		"../database/migrations/006_account_closure_moderation.sql",
		"../database/migrations/015_trades.sql",
		"../database/migrations/016_special_copy_ownership.sql",
	} {
		migration, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(migration)); err != nil {
			t.Fatalf("apply %s: %v", path, err)
		}
	}
	for _, query := range []string{
		`ALTER TABLE shopitem ADD COLUMN media_revision VARCHAR(64) NOT NULL DEFAULT ''`,
		`ALTER TABLE shopitem MODIFY id INT NOT NULL AUTO_INCREMENT`,
		`INSERT INTO users (id, username, displayname, mail, password, description, unikey, last_online, creation_date, hide_inventory, bucks)
		SELECT id, username, username, CONCAT(username, '@example.test'), '', '', username, NOW(), NOW(), id = 2, IF(id IN (1, 4), 0, 100)
		FROM (SELECT 1 AS id, 'creator' AS username UNION ALL SELECT 2, 'private'
		UNION ALL SELECT 3, 'buyer' UNION ALL SELECT 4, 'poor'
		UNION ALL SELECT 5, 'other' UNION ALL SELECT 6, 'public') fixture`,
		`INSERT INTO shopitem (id, name, special, stock, original_stock) VALUES (1, 'Legacy', 'true', 2, 2)`,
		`INSERT INTO crate (iid, uid, bv) VALUES (1, 6, 'awarded')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}

	repo := NewShopRepository(db)
	legacy, err := repo.GetSpecialCopies(1, 6)
	if err != nil || len(legacy) != 1 || legacy[0].Serial != 1 {
		t.Fatalf("legacy copy = %+v, %v", legacy, err)
	}
	var remaining int
	if err := db.QueryRow(`SELECT stock FROM shopitem WHERE id = 1`).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("legacy stock = %d, %v", remaining, err)
	}

	itemID, err := repo.Create(1, "Special shirt", "", "shirts", 10, 0, "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateApproval(itemID, models.ShopApprovalApproved, ""); err != nil {
		t.Fatal(err)
	}
	first, err := repo.PurchaseItem(2, itemID, "vertices")
	if err != nil || first == nil || first.Serial != 1 {
		t.Fatalf("first purchase = %+v, %v", first, err)
	}
	if err := repo.SetSpecialListing(2, itemID, 1, 50, 0); !errors.Is(err, models.ErrSpecialNotResellable) {
		t.Fatalf("listing before sellout: %v", err)
	}
	if _, err := repo.PurchaseItem(2, itemID, "vertices"); err == nil || err.Error() != "already owned" {
		t.Fatalf("duplicate primary purchase: %v", err)
	}
	type purchase struct {
		userID int
		crate  *models.Crate
		err    error
	}
	primary := make(chan purchase, 2)
	for _, userID := range []int{5, 6} {
		go func() {
			crate, err := repo.PurchaseItem(userID, itemID, "vertices")
			primary <- purchase{userID, crate, err}
		}()
	}
	winner, loser := <-primary, <-primary
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || winner.crate == nil || winner.crate.Serial != 2 || loser.err == nil || loser.err.Error() != "item is out of stock" {
		t.Fatalf("last primary stock: %+v, %+v", winner, loser)
	}
	if err := repo.SetSpecialListing(3, itemID, 1, 50, 0); !errors.Is(err, models.ErrSpecialNotOwner) {
		t.Fatalf("listing another user's serial: %v", err)
	}
	for _, update := range []struct {
		price   int
		version int64
	}{{50, 0}, {0, 1}, {50, 2}} {
		if err := repo.SetSpecialListing(2, itemID, 1, update.price, update.version); err != nil {
			t.Fatal(err)
		}
	}
	owners, err := repo.GetSpecialOwners(itemID, 10, 0)
	if err != nil || len(owners) != 1 || owners[0].UserID != winner.userID || owners[0].Serial != 2 {
		t.Fatalf("public owners = %+v, %v", owners, err)
	}
	listings, err := repo.GetSpecialListings(itemID, 2, 10, 0)
	if err != nil || len(listings) != 1 || listings[0].SellerID != 0 || listings[0].SellerName != "" || listings[0].Version != 3 || !listings[0].IsOwnListing {
		t.Fatalf("listings = %+v, %v", listings, err)
	}
	for _, attempt := range []struct {
		buyer   int
		version int64
		want    error
	}{
		{3, 1, models.ErrSpecialListingChanged},
		{2, 3, models.ErrSpecialOwnListing},
		{4, 3, models.ErrSpecialInsufficientFunds},
	} {
		if _, err := repo.BuySpecialListing(attempt.buyer, itemID, 1, attempt.version); !errors.Is(err, attempt.want) {
			t.Fatalf("buyer %d: got %v, want %v", attempt.buyer, err, attempt.want)
		}
	}
	if _, err := db.Exec(`INSERT INTO avatar (id, shirt) VALUES (2, ?)`, itemID); err != nil {
		t.Fatal(err)
	}
	resales := make(chan purchase, 2)
	for _, userID := range []int{3, winner.userID} {
		go func() {
			seller, err := repo.BuySpecialListing(userID, itemID, 1, 3)
			if err == nil && seller != 2 {
				err = fmt.Errorf("unexpected seller %d", seller)
			}
			resales <- purchase{userID: userID, err: err}
		}()
	}
	buyer, failed := <-resales, <-resales
	if buyer.err != nil {
		buyer, failed = failed, buyer
	}
	if buyer.err != nil || !errors.Is(failed.err, models.ErrSpecialListingChanged) {
		t.Fatalf("concurrent resale: %+v, %+v", buyer, failed)
	}
	if repo.HasItem(2, itemID) {
		t.Fatal("seller still owns the sold serial")
	}
	received, err := repo.GetSpecialCopies(itemID, buyer.userID)
	if err != nil || len(received) == 0 || received[0].Serial != 1 || received[0].Price != 0 {
		t.Fatalf("transferred copy = %+v, %v", received, err)
	}
	balances := map[int]int{1: 20, 2: 140, 4: 0, 3: 100, winner.userID: 90}
	balances[buyer.userID] -= 50
	for userID, want := range balances {
		var balance int
		if err := db.QueryRow(`SELECT bucks FROM users WHERE id = ?`, userID).Scan(&balance); err != nil || balance != want {
			t.Fatalf("user %d balance = %d, %v, want %d", userID, balance, err, want)
		}
	}
	var equipped int
	if err := db.QueryRow(`SELECT shirt FROM avatar WHERE id = 2`).Scan(&equipped); err != nil || equipped != 0 {
		t.Fatalf("seller's equipped shirt = %d, %v", equipped, err)
	}

	if buyer.userID == 3 {
		if err := repo.SetSpecialListing(3, itemID, 1, 10, received[0].Version); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.BuySpecialListing(winner.userID, itemID, 1, received[0].Version+1); err != nil {
			t.Fatalf("buying a second serial: %v", err)
		}
	}
	copies, err := repo.GetSpecialCopies(itemID, winner.userID)
	if err != nil || len(copies) != 2 || copies[0].Serial != 1 || copies[1].Serial != 2 {
		t.Fatalf("owner's copies = %+v, %v", copies, err)
	}
	if _, err := db.Exec(`INSERT INTO avatar (id, shirt) VALUES (?, ?)`, winner.userID, itemID); err != nil {
		t.Fatal(err)
	}
	trades := NewTradeRepository(repo)
	ctx := context.Background()
	_, _, tradable, _, err := trades.Inventory(ctx, winner.userID, 3)
	if err != nil || len(tradable) != 2 {
		t.Fatalf("tradable copies = %+v, %v", tradable, err)
	}
	offer, _, err := trades.Create(ctx, winner.userID, 3, models.TradeTerms{Give: []int{tradable[0].CrateID}}, 0, "trade-one")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := trades.Respond(ctx, offer, 3, "accept"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT shirt FROM avatar WHERE id = ?`, winner.userID).Scan(&equipped); err != nil || equipped != itemID {
		t.Fatalf("seller's equipped shirt after sending one copy = %d, %v", equipped, err)
	}
	offer, _, err = trades.Create(ctx, winner.userID, 3, models.TradeTerms{Give: []int{tradable[1].CrateID}}, 0, "trade-two")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := trades.Respond(ctx, offer, 3, "accept"); err != nil {
		t.Fatalf("trading to a user who already owns a serial: %v", err)
	}
	copies, err = repo.GetSpecialCopies(itemID, 3)
	if err != nil || len(copies) != 2 || copies[0].Serial != 1 || copies[1].Serial != 2 {
		t.Fatalf("received copies = %+v, %v", copies, err)
	}
	if err := db.QueryRow(`SELECT shirt FROM avatar WHERE id = ?`, winner.userID).Scan(&equipped); err != nil || equipped != 0 {
		t.Fatalf("seller's equipped shirt after sending last copy = %d, %v", equipped, err)
	}
	offer, _, err = trades.Create(ctx, 3, winner.userID, models.TradeTerms{
		Give: []int{tradable[0].CrateID, tradable[1].CrateID},
	}, 0, "trade-both")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := trades.Respond(ctx, offer, winner.userID, "accept"); err != nil {
		t.Fatalf("trading both serials in one offer: %v", err)
	}
	_, _, returned, _, err := trades.Inventory(ctx, winner.userID, 3)
	if err != nil || len(returned) != 2 || returned[0].CrateID != tradable[0].CrateID || returned[1].CrateID != tradable[1].CrateID {
		t.Fatalf("returned copies = %+v, %v", returned, err)
	}
}
