package repository

import (
	"context"
	"strconv"
)

const dailyRewardBatchSize = 500

const dailyRewardDue = "(last_daily_reward IS NULL OR last_daily_reward < UTC_DATE())"
const dailyRewardNoticeDue = `(last_daily_reward_notice IS NULL OR last_daily_reward_notice < UTC_DATE())
	AND (last_daily_reward IS NULL OR last_daily_reward <= UTC_DATE())`

const dailyRewardUpdate = `UPDATE users
	SET bits = bits + ?, bucks = bucks + ?, last_daily_reward = UTC_DATE()
	WHERE ` + dailyRewardDue

func (r *UserRepository) AwardDailyRewards(ctx context.Context, tickets, vertices int) (int64, error) {
	var awarded int64
	for {
		result, err := r.db.ExecContext(ctx, dailyRewardUpdate+" LIMIT "+strconv.Itoa(dailyRewardBatchSize), tickets, vertices)
		if err != nil {
			return awarded, err
		}
		batch, err := result.RowsAffected()
		awarded += batch
		if err != nil || batch < dailyRewardBatchSize {
			return awarded, err
		}
	}
}

func (r *UserRepository) DailyRewardNoticePending(ctx context.Context, userID int) (bool, error) {
	var pending bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE id = ? AND "+dailyRewardNoticeDue+")", userID).Scan(&pending)
	return pending, err
}

func (r *UserRepository) ClaimDailyRewardNotice(ctx context.Context, userID, tickets, vertices int) (bits, bucks int, claimed bool, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, false, err
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx, `UPDATE users SET
		bits = bits + IF(`+dailyRewardDue+`, ?, 0),
		bucks = bucks + IF(`+dailyRewardDue+`, ?, 0),
		last_daily_reward = UTC_DATE(), last_daily_reward_notice = UTC_DATE()
		WHERE id = ? AND `+dailyRewardNoticeDue, tickets, vertices, userID)
	if err != nil {
		return 0, 0, false, err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return 0, 0, false, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT bits, bucks FROM users WHERE id = ?", userID).Scan(&bits, &bucks); err != nil {
		return 0, 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, false, err
	}
	return bits, bucks, true, nil
}
