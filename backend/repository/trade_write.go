package repository

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"

	"vertexia-frontend/backend/models"
)

type tradeCopy struct {
	models.TradeItem
	owner int
	slot  int
}

type tradeHeader struct {
	sender, receiver                 int
	senderVertices, receiverVertices int64
	state                            string
	expired                          bool
}

func lockTrade(ctx context.Context, tx *sql.Tx, id int64, viewer int) (tradeHeader, error) {
	var t tradeHeader
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(sender_id, 0), COALESCE(receiver_id, 0),
		sender_vertices, receiver_vertices, state, expires_at <= NOW()
		FROM trade_offers WHERE id = ? AND (sender_id = ? OR receiver_id = ?) FOR UPDATE`, id, viewer, viewer).
		Scan(&t.sender, &t.receiver, &t.senderVertices, &t.receiverVertices, &t.state, &t.expired)
	if errors.Is(err, sql.ErrNoRows) {
		err = models.ErrTradeNotFound
	}
	return t, err
}

func validateTradeTerms(terms models.TradeTerms) error {
	if terms.GiveVertices < 0 || terms.ReceiveVertices < 0 || terms.GiveVertices > math.MaxInt32 ||
		terms.ReceiveVertices > math.MaxInt32 || len(terms.Give) > models.TradeSlots || len(terms.Receive) > models.TradeSlots {
		return models.ErrTradeTerms
	}
	seen := make(map[int]bool)
	for _, side := range [][]int{terms.Give, terms.Receive} {
		for _, id := range side {
			if id <= 0 || id > math.MaxInt32 || seen[id] {
				return models.ErrTradeTerms
			}
			seen[id] = true
		}
	}
	if len(seen) == 0 && terms.GiveVertices == 0 && terms.ReceiveVertices == 0 {
		return models.ErrTradeEmpty
	}
	return nil
}

func lockTradeCopies(ctx context.Context, tx *sql.Tx, sender, receiver int, terms models.TradeTerms) ([]tradeCopy, error) {
	copies := make([]tradeCopy, 0, len(terms.Give)+len(terms.Receive))
	for _, side := range []struct {
		owner int
		ids   []int
	}{{sender, terms.Give}, {receiver, terms.Receive}} {
		for i, id := range side.ids {
			copy := tradeCopy{TradeItem: models.TradeItem{CrateID: id}, owner: side.owner, slot: i + 1}
			err := tx.QueryRowContext(ctx, "SELECT iid FROM crate WHERE id = ?", id).Scan(&copy.ItemID)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, models.ErrTradeCopy
			}
			if err != nil {
				return nil, err
			}
			copies = append(copies, copy)
		}
	}
	type shopItem struct{ name, kind string }
	items := make(map[int]shopItem)
	itemIDs := make([]int, 0, len(copies))
	for _, copy := range copies {
		itemIDs = append(itemIDs, copy.ItemID)
	}
	slices.Sort(itemIDs)
	for _, id := range slices.Compact(itemIDs) {
		var item shopItem
		var special, approval string
		var deleted bool
		err := tx.QueryRowContext(ctx, `SELECT name, type, special, deleted, approval_state
			FROM shopitem WHERE id = ? FOR UPDATE`, id).Scan(&item.name, &item.kind, &special, &deleted, &approval)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (deleted || special != "true" || approval != models.ShopApprovalApproved)) {
			return nil, models.ErrTradeCopy
		}
		if err != nil {
			return nil, err
		}
		items[id] = item
	}
	slices.SortFunc(copies, func(a, b tradeCopy) int { return a.CrateID - b.CrateID })
	for i := range copies {
		copy := &copies[i]
		var owner, itemID, listing int
		err := tx.QueryRowContext(ctx, `SELECT c.uid, c.iid, sc.serial, sc.listing_price, sc.listing_version
			FROM crate c JOIN shop_special_copies sc ON sc.crate_id = c.id AND sc.item_id = c.iid
			WHERE c.id = ? FOR UPDATE`, copy.CrateID).Scan(&owner, &itemID, &copy.Serial, &listing, &copy.Version)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (owner != copy.owner || itemID != copy.ItemID || listing != 0)) {
			return nil, models.ErrTradeCopy
		}
		if err != nil {
			return nil, err
		}
		copy.Name, copy.Type = items[itemID].name, items[itemID].kind
	}
	return copies, nil
}

func lockTradeUsers(ctx context.Context, tx *sql.Tx, sender, receiver int) (models.TradeParty, models.TradeParty, error) {
	for _, id := range []int{min(sender, receiver), max(sender, receiver)} {
		var present int
		err := tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id = ? FOR UPDATE", id).Scan(&present)
		if errors.Is(err, sql.ErrNoRows) {
			err = models.ErrTradeNotFound
		}
		if err != nil {
			return models.TradeParty{}, models.TradeParty{}, err
		}
	}
	from, err := readTradeParty(ctx, tx, sender)
	if err != nil {
		return from, models.TradeParty{}, err
	}
	to, err := readTradeParty(ctx, tx, receiver)
	return from, to, err
}

func tradeOwnership(ctx context.Context, tx *sql.Tx, copies []tradeCopy, sender, receiver int) (map[int]bool, error) {
	swapped := make(map[int]bool)
	seen := make(map[int]bool)
	for _, copy := range copies {
		if seen[copy.ItemID] {
			swapped[copy.ItemID] = true
		}
		seen[copy.ItemID] = true
	}
	for _, copy := range copies {
		if swapped[copy.ItemID] {
			continue
		}
		other := otherTrader(copy.owner, sender, receiver)
		var owned bool
		err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM crate WHERE uid = ? AND iid = ?)", other, copy.ItemID).Scan(&owned)
		if err != nil {
			return nil, err
		}
		if owned {
			return nil, models.ErrTradeDuplicate
		}
	}
	return swapped, nil
}

func otherTrader(owner, sender, receiver int) int {
	if owner == sender {
		return receiver
	}
	return sender
}

func existingTradeRequest(ctx context.Context, tx *sql.Tx, sender int, key string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM trade_offers WHERE sender_id = ? AND request_key = ?`, sender, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return id, err
}

func (r *TradeRepository) Create(ctx context.Context, sender, receiver int, terms models.TradeTerms, counterOf int64, key string) (id int64, created bool, err error) {
	if r == nil || r.shop.specialAvailable() != nil {
		return 0, false, models.ErrTradeUnavailable
	}
	if sender <= 0 || receiver <= 0 || sender == receiver {
		return 0, false, models.ErrTradeNotFound
	}
	if err := validateTradeTerms(terms); err != nil {
		return 0, false, err
	}
	tx, err := r.shop.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	if id, err := existingTradeRequest(ctx, tx, sender, key); id != 0 || err != nil {
		return id, false, err
	}
	if counterOf != 0 {
		original, err := lockTrade(ctx, tx, counterOf, sender)
		if err != nil {
			return 0, false, err
		}
		if original.sender != receiver || original.receiver != sender {
			return 0, false, models.ErrTradeNotFound
		}
		if original.state != "pending" || original.expired {
			if id, err := existingTradeRequest(ctx, tx, sender, key); id != 0 || err != nil {
				return id, false, err
			}
			return 0, false, models.ErrTradeClosed
		}
	}
	copies, err := lockTradeCopies(ctx, tx, sender, receiver, terms)
	if err != nil {
		return 0, false, err
	}
	from, _, err := lockTradeUsers(ctx, tx, sender, receiver)
	if err != nil {
		return 0, false, err
	}
	if id, err := existingTradeRequest(ctx, tx, sender, key); id != 0 || err != nil {
		return id, false, err
	}
	if terms.GiveVertices > from.Vertices {
		return 0, false, models.ErrTradeFunds
	}
	if _, err := tradeOwnership(ctx, tx, copies, sender, receiver); err != nil {
		return 0, false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO trade_offers
		(sender_id, receiver_id, sender_vertices, receiver_vertices, expires_at, counter_of, request_key)
		VALUES (?, ?, ?, ?, NOW() + INTERVAL 7 DAY, NULLIF(?, 0), ?)`,
		sender, receiver, terms.GiveVertices, terms.ReceiveVertices, counterOf, key)
	if err != nil {
		return 0, false, err
	}
	id, err = res.LastInsertId()
	if err != nil {
		return 0, false, err
	}
	for _, copy := range copies {
		side := "sender"
		if copy.owner == receiver {
			side = "receiver"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO trade_offer_items
			(trade_id, side, slot, crate_id, item_id, item_name, item_type, serial, copy_version)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, side, copy.slot, copy.CrateID, copy.ItemID, copy.Name, copy.Type, copy.Serial, copy.Version); err != nil {
			return 0, false, err
		}
	}
	if counterOf != 0 {
		if err := closeTrade(ctx, tx, counterOf, "countered"); err != nil {
			return 0, false, err
		}
	}
	err = tx.Commit()
	return id, err == nil, err
}

func closeTrade(ctx context.Context, tx *sql.Tx, id int64, state string) error {
	result, err := tx.ExecContext(ctx, `UPDATE trade_offers SET state = ?, closed_at = NOW()
		WHERE id = ? AND state = 'pending' AND expires_at > NOW()`, state, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected != 1 {
		return models.ErrTradeClosed
	}
	return err
}

func (r *TradeRepository) Respond(ctx context.Context, id int64, viewer int, action string) ([]int, error) {
	tx, err := r.shop.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t, err := lockTrade(ctx, tx, id, viewer)
	if err != nil {
		return nil, err
	}
	if (action == "cancel" && viewer != t.sender) || (action != "cancel" && viewer != t.receiver) {
		return nil, models.ErrTradeNotFound
	}
	if t.state != "pending" || t.expired {
		return nil, models.ErrTradeClosed
	}
	var rerender []int
	switch action {
	case "accept":
		if r.shop.specialAvailable() != nil {
			return nil, models.ErrTradeUnavailable
		}
		rerender, err = completeTrade(ctx, tx, id, t)
	case "decline":
		err = closeTrade(ctx, tx, id, "declined")
	case "cancel":
		err = closeTrade(ctx, tx, id, "cancelled")
	default:
		return nil, models.ErrTradeNotFound
	}
	if err != nil {
		return nil, err
	}
	return rerender, tx.Commit()
}

func offeredTerms(ctx context.Context, tx *sql.Tx, id int64, t tradeHeader) (models.TradeTerms, map[int]int64, error) {
	terms := models.TradeTerms{GiveVertices: t.senderVertices, ReceiveVertices: t.receiverVertices}
	versions := make(map[int]int64)
	rows, err := tx.QueryContext(ctx, `SELECT side, crate_id, COALESCE(copy_version, -1)
		FROM trade_offer_items WHERE trade_id = ?`, id)
	if err != nil {
		return terms, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var side string
		var crateID int
		var version int64
		if err := rows.Scan(&side, &crateID, &version); err != nil {
			return terms, nil, err
		}
		versions[crateID] = version
		if side == "sender" {
			terms.Give = append(terms.Give, crateID)
		} else {
			terms.Receive = append(terms.Receive, crateID)
		}
	}
	return terms, versions, rows.Err()
}

func completeTrade(ctx context.Context, tx *sql.Tx, id int64, t tradeHeader) ([]int, error) {
	if t.sender == 0 || t.receiver == 0 {
		return nil, models.ErrTradeClosed
	}
	terms, versions, err := offeredTerms(ctx, tx, id, t)
	if err != nil {
		return nil, err
	}
	if err = validateTradeTerms(terms); err != nil {
		return nil, err
	}
	copies, err := lockTradeCopies(ctx, tx, t.sender, t.receiver, terms)
	if err != nil {
		return nil, err
	}
	for _, copy := range copies {
		if versions[copy.CrateID] != copy.Version {
			return nil, models.ErrTradeCopy
		}
	}
	from, to, err := lockTradeUsers(ctx, tx, t.sender, t.receiver)
	if err != nil {
		return nil, err
	}
	if terms.GiveVertices > from.Vertices || terms.ReceiveVertices > to.Vertices {
		return nil, models.ErrTradeFunds
	}
	delta := terms.GiveVertices - terms.ReceiveVertices
	if from.Vertices-delta > math.MaxInt32 || to.Vertices+delta > math.MaxInt32 {
		return nil, models.ErrTradeBalance
	}
	swapped, err := tradeOwnership(ctx, tx, copies, t.sender, t.receiver)
	if err != nil {
		return nil, err
	}
	if delta != 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET bucks = bucks + CASE WHEN id = ? THEN ? ELSE ? END
			WHERE id IN (?, ?)`, t.sender, -delta, delta, t.sender, t.receiver); err != nil {
			return nil, err
		}
	}

	for _, copy := range copies {
		if swapped[copy.ItemID] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM crate WHERE id = ?", copy.CrateID); err != nil {
				return nil, err
			}
		}
	}
	rerender := make(map[int]bool)
	for _, copy := range copies {
		other := otherTrader(copy.owner, t.sender, t.receiver)
		if swapped[copy.ItemID] {
			if _, err := tx.ExecContext(ctx, `INSERT INTO crate (id, iid, uid, bv) VALUES (?, ?, ?, 'trade')`,
				copy.CrateID, copy.ItemID, other); err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO shop_special_copies (crate_id, item_id, serial, listing_version)
				VALUES (?, ?, ?, ?)`, copy.CrateID, copy.ItemID, copy.Serial, copy.Version+1); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE crate SET uid = ?, bv = 'trade', aid = 0, price = 0, date = NOW()
			WHERE id = ?`, other, copy.CrateID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE shop_special_copies SET listing_version = listing_version + 1
			WHERE crate_id = ?`, copy.CrateID); err != nil {
			return nil, err
		}
		if err := unequipAvatarItem(tx, copy.owner, copy.Type, copy.ItemID); err != nil {
			return nil, err
		}
		rerender[copy.owner] = true
	}
	var affected []int
	for owner := range rerender {
		affected = append(affected, owner)
	}
	return affected, closeTrade(ctx, tx, id, "completed")
}

func (r *TradeRepository) CloseAll(ctx context.Context, viewer int, tab string) error {
	column, state := "receiver_id", "declined"
	if tab == "outbound" {
		column, state = "sender_id", "cancelled"
	}
	_, err := r.shop.db.ExecContext(ctx, `UPDATE trade_offers t SET state = ?, closed_at = NOW()
		WHERE t.`+column+` = ? AND t.state = 'pending' AND `+tradeState+` = 'pending'`, state, viewer)
	return err
}
