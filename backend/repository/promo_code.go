package repository

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/go-sql-driver/mysql"
	"wempotexia-frontend/backend/models"
)

func duplicateKey(err error) bool {
	var mysqlErr *mysql.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}

func (r *ShopRepository) CreatePromoCode(ctx context.Context, adminID int, promo models.PromoCode) error {
	var result sql.Result
	var err error
	if promo.ItemID > 0 {
		result, err = r.db.ExecContext(ctx, `INSERT INTO promo_codes (code, created_by, item_id)
		SELECT ?, ?, id FROM shopitem WHERE id = ? AND deleted = 0 AND approval_state = 'approved'`,
			promo.Code, adminID, promo.ItemID)
	} else {
		result, err = r.db.ExecContext(ctx, `INSERT INTO promo_codes (code, created_by, vertices, tickets)
		VALUES (?, ?, ?, ?)`, promo.Code, adminID, promo.Vertices, promo.Tickets)
	}
	if duplicateKey(err) {
		return models.ErrPromoCodeTaken
	}
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err == nil && rows == 0 {
		return models.ErrPromoItemUnavailable
	}
	return err
}

func (r *ShopRepository) RecentPromoCodes(ctx context.Context) ([]models.PromoCode, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT p.code, COALESCE(p.item_id, 0), COALESCE(s.name, ''), p.vertices, p.tickets,
				       (SELECT COUNT(*) FROM promo_code_redemptions WHERE promo_code_id = p.id)
	FROM promo_codes p LEFT JOIN shopitem s ON s.id = p.item_id
	ORDER BY p.id DESC LIMIT 25`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var codes []models.PromoCode
	for rows.Next() {
		var code models.PromoCode
		if err := rows.Scan(&code.Code, &code.ItemID, &code.ItemName, &code.Vertices, &code.Tickets, &code.Claims); err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	return codes, rows.Err()
}

func (r *ShopRepository) RedeemPromoCode(ctx context.Context, userID int, code string) (models.PromoCode, error) {
	var promo models.PromoCode
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return promo, err
	}
	defer tx.Rollback()

	var promoID int
	err = tx.QueryRowContext(ctx, `SELECT id, COALESCE(item_id, 0), vertices, tickets FROM promo_codes WHERE code = ?`, code).
		Scan(&promoID, &promo.ItemID, &promo.Vertices, &promo.Tickets)
	if errors.Is(err, sql.ErrNoRows) {
		return promo, models.ErrPromoCodeNotFound
	}
	if err != nil {
		return promo, err
	}

	var stock, originalStock int
	var special bool
	if promo.ItemID > 0 {
		err = tx.QueryRowContext(ctx, `SELECT name, stock, original_stock, special = 'true' FROM shopitem
		WHERE id = ? AND deleted = 0 AND approval_state = 'approved' FOR UPDATE`, promo.ItemID).
			Scan(&promo.ItemName, &stock, &originalStock, &special)
		if errors.Is(err, sql.ErrNoRows) {
			return promo, models.ErrPromoItemUnavailable
		}
		if err != nil {
			return promo, err
		}
	}

	var bucks, bits int64
	if err := tx.QueryRowContext(ctx, `SELECT bucks, bits FROM users WHERE id = ? FOR UPDATE`, userID).Scan(&bucks, &bits); err != nil {
		return promo, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO promo_code_redemptions (promo_code_id, user_id) VALUES (?, ?)`, promoID, userID)
	if duplicateKey(err) {
		return promo, models.ErrPromoCodeRedeemed
	}
	if err != nil {
		return promo, err
	}

	if promo.ItemID > 0 {
		if (originalStock > 0 && stock <= 0) || (special && (originalStock <= 0 || r.specialAvailable() != nil)) {
			return promo, models.ErrPromoItemUnavailable
		}
		err = ensureCrateCopyAvailable(ctx, tx, userID, promo.ItemID)
		if errors.Is(err, errShopOwned) {
			return promo, models.ErrPromoItemOwned
		}
		if err != nil {
			return promo, err
		}
		_, err = addShopCopy(ctx, tx, userID, promo.ItemID, models.BoughtViaAwarded, 0, stock, originalStock, special)
		if errors.Is(err, errShopOutOfStock) {
			return promo, models.ErrPromoItemUnavailable
		}
	} else {
		if bucks+int64(promo.Vertices) > math.MaxInt32 || bits+int64(promo.Tickets) > math.MaxInt32 {
			return promo, models.ErrPromoBalanceLimit
		}
		_, err = tx.ExecContext(ctx, `UPDATE users SET bucks = bucks + ?, bits = bits + ? WHERE id = ?`, promo.Vertices, promo.Tickets, userID)
	}
	if err != nil {
		return promo, err
	}
	return promo, tx.Commit()
}
