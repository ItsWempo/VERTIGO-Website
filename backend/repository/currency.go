package repository

import (
	"context"
	"errors"
	"math"
)

var (
	ErrInsufficientCurrency = errors.New("you do not have enough currency for this exchange")
	ErrCurrencyBalanceLimit = errors.New("this exchange would exceed your balance limit")
)

func (r *UserRepository) ExchangeCurrency(ctx context.Context, userID int, vertices, tickets int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var bucks, bits int64
	err = tx.QueryRowContext(ctx, "SELECT bucks, bits FROM users WHERE id = ? FOR UPDATE", userID).Scan(&bucks, &bits)
	if err != nil {
		return err
	}
	if (vertices < 0 && bucks < -vertices) || (tickets < 0 && bits < -tickets) {
		return ErrInsufficientCurrency
	}
	if bucks+vertices > math.MaxInt32 || bits+tickets > math.MaxInt32 {
		return ErrCurrencyBalanceLimit
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET bucks = bucks + ?, bits = bits + ? WHERE id = ?", vertices, tickets, userID); err != nil {
		return err
	}
	return tx.Commit()
}
