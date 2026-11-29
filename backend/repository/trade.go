package repository

import (
	"context"
	"database/sql"
	"errors"

	"vertexia-frontend/backend/models"
)

type TradeRepository struct {
	shop *ShopRepository
}

func NewTradeRepository(shop *ShopRepository) *TradeRepository {
	if shop.db == nil {
		return nil
	}
	return &TradeRepository{shop: shop}
}

const tradeState = `CASE
	WHEN t.state <> 'pending' THEN t.state
	WHEN t.expires_at <= NOW() THEN 'expired'
	WHEN t.sender_id IS NULL OR t.receiver_id IS NULL OR EXISTS (
		SELECT 1 FROM trade_offer_items ti
		LEFT JOIN crate c ON c.id = ti.crate_id
		LEFT JOIN shop_special_copies sc ON sc.crate_id = c.id AND sc.item_id = c.iid
		LEFT JOIN shopitem s ON s.id = c.iid
		WHERE ti.trade_id = t.id AND (
			c.id IS NULL OR c.iid <> ti.item_id OR
			c.uid <> IF(ti.side = 'sender', t.sender_id, t.receiver_id) OR
			sc.crate_id IS NULL OR NOT (sc.listing_version <=> ti.copy_version) OR sc.listing_price <> 0 OR
			s.id IS NULL OR s.special <> 'true' OR s.deleted <> 0 OR s.approval_state <> 'approved'
		)
	) THEN 'unavailable'
	ELSE 'pending' END`

const tradeOfferColumns = `t.id, COALESCE(t.counter_of, 0), COALESCE(counter.id, 0),
	COALESCE(t.sender_id, 0), COALESCE(su.username, ''), COALESCE(su.displayname, ''), t.sender_vertices,
	COALESCE(t.receiver_id, 0), COALESCE(ru.username, ''), COALESCE(ru.displayname, ''), t.receiver_vertices,
	` + tradeState + ` AS effective_state, t.created_at, t.expires_at`

const tradeOfferJoins = ` FROM trade_offers t
	LEFT JOIN users su ON su.id = t.sender_id
	LEFT JOIN users ru ON ru.id = t.receiver_id
	LEFT JOIN trade_offers counter ON counter.counter_of = t.id`

func scanTradeOffer(row interface{ Scan(...any) error }) (models.TradeOffer, error) {
	var t models.TradeOffer
	err := row.Scan(&t.ID, &t.CounterOf, &t.CounterID,
		&t.Sender.ID, &t.Sender.Username, &t.Sender.DisplayName, &t.Sender.Vertices,
		&t.Receiver.ID, &t.Receiver.Username, &t.Receiver.DisplayName, &t.Receiver.Vertices,
		&t.State, &t.CreatedAt, &t.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = models.ErrTradeNotFound
	}
	return t, err
}

func (r *TradeRepository) List(ctx context.Context, viewer int, tab string, limit, offset int) ([]models.TradeOffer, error) {
	var filter, state string
	args := []any{viewer}
	switch tab {
	case "outbound":
		filter, state = "t.sender_id = ? AND t.state = 'pending'", "effective_state = 'pending'"
	case "completed", "inactive":
		filter = "(t.sender_id = ? OR t.receiver_id = ?)"
		args = append(args, viewer)
		state = "effective_state = 'completed'"
		if tab == "inactive" {
			state = "effective_state NOT IN ('pending', 'completed')"
		}
	default:
		filter, state = "t.receiver_id = ? AND t.state = 'pending'", "effective_state = 'pending'"
	}
	args = append(args, limit, offset)
	rows, err := r.shop.db.QueryContext(ctx, `SELECT * FROM (SELECT `+tradeOfferColumns+
		tradeOfferJoins+` WHERE `+filter+`) offers WHERE `+state+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var offers []models.TradeOffer
	for rows.Next() {
		offer, err := scanTradeOffer(rows)
		if err != nil {
			return nil, err
		}
		offers = append(offers, offer)
	}
	return offers, rows.Err()
}

func (r *TradeRepository) InboundCount(ctx context.Context, viewer int) (int, error) {
	var count int
	err := r.shop.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM trade_offers t
		WHERE t.receiver_id = ? AND t.state = 'pending' AND `+tradeState+` = 'pending'`, viewer).Scan(&count)
	return count, err
}

func (r *TradeRepository) Offer(ctx context.Context, viewer int, id int64, legacy bool) (models.TradeOffer, error) {
	key := "t.id"
	if legacy {
		key = "t.legacy_id"
	}
	t, err := scanTradeOffer(r.shop.db.QueryRowContext(ctx, `SELECT `+tradeOfferColumns+
		tradeOfferJoins+` WHERE `+key+` = ? AND (t.sender_id = ? OR t.receiver_id = ?)`, id, viewer, viewer))
	if err != nil {
		return t, err
	}
	rows, err := r.shop.db.QueryContext(ctx, `SELECT side, crate_id, item_id, item_name, item_type, serial
		FROM trade_offer_items WHERE trade_id = ? ORDER BY side, slot`, t.ID)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var side string
		var item models.TradeItem
		if err := rows.Scan(&side, &item.CrateID, &item.ItemID, &item.Name, &item.Type, &item.Serial); err != nil {
			return t, err
		}
		if side == "sender" {
			t.SenderItems = append(t.SenderItems, item)
		} else {
			t.ReceiverItems = append(t.ReceiverItems, item)
		}
	}
	return t, rows.Err()
}

const tradePartyJoins = ` FROM users u LEFT JOIN trade_preferences p ON p.user_id = u.id
	LEFT JOIN account_closures ac ON ac.user_id = u.id`

const tradePartyAllowed = `u.hide_inventory = 0 AND COALESCE(p.enabled, 1) = 1 AND ac.user_id IS NULL
	AND NOT EXISTS (SELECT 1 FROM modhist m WHERE m.uid = u.id AND m.action_type = 'ban'
		AND m.status = 'active' AND (m.expires_at IS NULL OR m.expires_at > NOW()))`

const tradePartyQuery = `SELECT u.username, u.displayname, u.bucks, ` + tradePartyAllowed + tradePartyJoins + ` WHERE u.id = ?`

type tradeReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readTradeParty(ctx context.Context, reader tradeReader, id int) (models.TradeParty, error) {
	party := models.TradeParty{ID: id}
	var allowed bool
	err := reader.QueryRowContext(ctx, tradePartyQuery, id).Scan(&party.Username, &party.DisplayName, &party.Vertices, &allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return party, models.ErrTradeNotFound
	}
	if err == nil && !allowed {
		err = models.ErrTradePrivate
	}
	return party, err
}

func (r *TradeRepository) CanTrade(ctx context.Context, viewer, other int) bool {
	if r == nil || viewer == other || r.shop.specialAvailable() != nil {
		return false
	}
	var count int
	err := r.shop.db.QueryRowContext(ctx, `SELECT COUNT(*)`+tradePartyJoins+
		` WHERE u.id IN (?, ?) AND `+tradePartyAllowed,
		viewer, other).Scan(&count)
	return err == nil && count == 2
}

func (r *TradeRepository) Inventory(ctx context.Context, viewer, other int) (you, peer models.TradeParty, yours, theirs []models.TradeItem, err error) {
	if r == nil || r.shop.specialAvailable() != nil {
		err = models.ErrTradeUnavailable
		return
	}
	tx, err := r.shop.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return
	}
	defer tx.Rollback()
	you, err = readTradeParty(ctx, tx, viewer)
	if err != nil {
		return
	}
	peer, err = readTradeParty(ctx, tx, other)
	peer.Vertices = 0
	if err != nil {
		return
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.uid, c.id, c.iid, sc.serial, s.name, s.type
		FROM crate c JOIN shop_special_copies sc ON sc.crate_id = c.id AND sc.item_id = c.iid
		JOIN shopitem s ON s.id = c.iid
		WHERE c.uid IN (?, ?) AND sc.listing_price = 0
			AND s.special = 'true' AND s.deleted = 0 AND s.approval_state = 'approved'
		ORDER BY s.name, sc.serial, c.id`, viewer, other)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var owner int
		var item models.TradeItem
		if err = rows.Scan(&owner, &item.CrateID, &item.ItemID, &item.Serial, &item.Name, &item.Type); err != nil {
			return
		}
		if owner == viewer {
			yours = append(yours, item)
		} else {
			theirs = append(theirs, item)
		}
	}
	err = rows.Err()
	return
}

func (r *TradeRepository) Preference(ctx context.Context, userID int) (bool, error) {
	if r == nil {
		return true, nil
	}
	var enabled bool
	err := r.shop.db.QueryRowContext(ctx, `SELECT COALESCE(
		(SELECT enabled FROM trade_preferences WHERE user_id = ?), 1)`, userID).Scan(&enabled)
	return enabled, err
}

func (r *TradeRepository) SetPreference(ctx context.Context, userID int, enabled bool) error {
	tx, err := r.shop.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id = ? FOR UPDATE`, userID).Scan(&userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO trade_preferences (user_id, enabled)
		VALUES (?, ?) ON DUPLICATE KEY UPDATE enabled = VALUES(enabled)`, userID, enabled); err != nil {
		return err
	}
	return tx.Commit()
}
