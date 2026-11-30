package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"wempotexia-frontend/backend/models"
)

type AccountRepository struct {
	db *sql.DB
}

const accountDateTime = "2006-01-02 15:04:05.000000"

func NewAccountRepository(db *sql.DB) *AccountRepository {
	return &AccountRepository{db: db}
}

func (r *AccountRepository) IsClosing(userID int) (bool, error) {
	var closing bool
	err := r.db.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM users u WHERE u.id = ?
		AND NOT EXISTS(SELECT 1 FROM account_closures c WHERE c.user_id = u.id))`, userID).Scan(&closing)
	return closing, err
}

func (r *AccountRepository) AccessStatus(userID int) (bool, *models.AccountBan, error) {
	var closing bool
	var reason sql.NullString
	var expiresAt sql.NullTime
	err := r.db.QueryRow(`SELECT c.user_id IS NOT NULL, ban.reason, TIMESTAMPDIFF(SECOND, '1970-01-01', ban.expires_at)
		FROM users u LEFT JOIN account_closures c ON c.user_id = u.id
		LEFT JOIN modhist ban ON ban.id = (
			SELECT m.id FROM modhist m WHERE m.uid = u.id AND `+activeBanCondition+`
			ORDER BY m.expires_at IS NULL DESC, m.expires_at DESC, m.id DESC LIMIT 1
		) WHERE u.id = ?`, userID).Scan(&closing, &reason, moderationExpiry{&expiresAt})
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil, nil
	}
	if err != nil || closing || !reason.Valid {
		return closing, nil, err
	}
	return false, &models.AccountBan{Reason: reason.String, ExpiresAt: expiresAt}, nil
}

func (r *AccountRepository) CloseAccount(ctx context.Context, userID int, passwordHash string, now time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var currentHash string
	if err := tx.QueryRowContext(ctx, "SELECT password FROM users WHERE id = ? FOR UPDATE", userID).Scan(&currentHash); err != nil {
		return err
	}
	if currentHash != passwordHash {
		return errors.New("password changed while confirming account closure")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO account_closures (user_id, closed_at)
		VALUES (?, ?) ON DUPLICATE KEY UPDATE closed_at = closed_at`, userID, now.UTC().Format(accountDateTime)); err != nil {
		return err
	}
	replacementKey, err := models.GenerateRandomString(25)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET unikey = ?, email_verify_token = NULL, email_verify_expiry = NULL WHERE id = ?", replacementKey, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM remember_tokens WHERE uid = ?", userID); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *AccountRepository) DueAccounts(ctx context.Context, cutoff time.Time) ([]int, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT user_id FROM account_closures WHERE closed_at <= ? ORDER BY closed_at, user_id", cutoff.UTC().Format(accountDateTime))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *AccountRepository) PurgeAccount(ctx context.Context, userID int, cutoff time.Time, removeFiles func(AccountFiles) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var id int
	err = tx.QueryRowContext(ctx, "SELECT user_id FROM account_closures WHERE user_id = ? AND closed_at <= ? FOR UPDATE",
		userID, cutoff.UTC().Format(accountDateTime)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	files, err := readAccountFiles(ctx, tx, id)
	if err != nil {
		return err
	}

	for _, query := range accountErasureQueries {
		if _, err := tx.ExecContext(ctx, query, id); err != nil {
			return fmt.Errorf("erase account records (%s): %w", query, err)
		}
	}
	if err := removeFiles(files); err != nil {
		return err
	}
	return tx.Commit()
}

var accountErasureQueries = []string{
	"DELETE fi FROM feed_images fi JOIN feed f ON fi.feed_type = 'worldwide' AND fi.feed_id = f.id WHERE f.user_id = ?",
	"DELETE fi FROM feed_images fi JOIN ffeed f ON fi.feed_type = 'friends' AND fi.feed_id = f.id WHERE f.userid = ?",
	"DELETE fi FROM feed_images fi JOIN community_images i ON i.id = fi.image_id WHERE i.owner_id = ?",
	"DELETE fi FROM forum_images fi JOIN community_images i ON i.id = fi.image_id WHERE i.owner_id = ?",
	"DELETE FROM community_images WHERE owner_id = ?",
	"DELETE c FROM feed_comments c JOIN feed f ON c.feed_type = 'worldwide' AND c.feed_id = f.id WHERE f.user_id = ?",
	"DELETE c FROM feed_comments c JOIN ffeed f ON c.feed_type = 'friends' AND c.feed_id = f.id WHERE f.userid = ?",
	"UPDATE feed_comments c JOIN feed_comments p ON c.parent_id = p.id SET c.parent_id = NULL WHERE p.user_id = ?",
	"UPDATE comments c JOIN comments p ON c.parent_id = p.id SET c.parent_id = NULL WHERE p.user_id = ?",
	"UPDATE forum_replies r JOIN forum_replies p ON r.quote_id = p.id SET r.quote_id = 0, r.quote = 'false' WHERE p.user_id = ?",
	"DELETE r FROM forum_replies r JOIN forum_threads t ON t.id = r.thread_id WHERE t.user_id = ?",
	"DELETE FROM forum_replies WHERE user_id = ?",
	"DELETE FROM forum_threads WHERE user_id = ?",
	"DELETE r FROM clan_wall_reactions r JOIN clan_wall_posts p ON p.id = r.post_id WHERE p.user_id = ?",
	"DELETE r FROM clan_wall_reactions r JOIN clan_wall_posts p ON p.id = r.post_id JOIN clans c ON c.id = p.clan_id WHERE c.owner_id = ?",
	"DELETE FROM clan_wall_reactions WHERE user_id = ?",
	"DELETE p FROM clan_wall_posts p JOIN clans c ON c.id = p.clan_id WHERE c.owner_id = ?",
	"DELETE FROM clan_wall_posts WHERE user_id = ?",
	"DELETE a FROM clan_announcements a JOIN clans c ON c.id = a.clan_id WHERE c.owner_id = ?",
	"DELETE FROM clan_announcements WHERE user_id = ?",
	"DELETE r FROM clan_join_requests r JOIN clans c ON c.id = r.clan_id WHERE c.owner_id = ?",
	"DELETE FROM clan_join_requests WHERE user_id = ?",
	"DELETE m FROM clan_members m JOIN clans c ON c.id = m.clan_id WHERE c.owner_id = ?",
	"DELETE FROM clan_members WHERE user_id = ?",
	"DELETE r FROM clan_roles r JOIN clans c ON c.id = r.clan_id WHERE c.owner_id = ?",
	"UPDATE users u JOIN clans c ON c.id = u.primary_clan SET u.primary_clan = 0 WHERE c.owner_id = ?",
	"DELETE FROM clans WHERE owner_id = ?",
	"DELETE c FROM comments c JOIN games g ON c.target_type = 'game' AND c.target_id = g.id WHERE g.creatorid = ?",
	"DELETE FROM games WHERE creatorid = ?",
	"DELETE c FROM comments c JOIN shopitem i ON c.target_type = 'shop' AND c.target_id = i.id WHERE i.cid = ? AND i.creator_type = 'user'",
	"DELETE c FROM crate c JOIN shopitem i ON i.id = c.iid WHERE i.cid = ? AND i.creator_type = 'user'",
	"DELETE s FROM shop_special_copies s JOIN shopitem i ON i.id = s.item_id WHERE i.cid = ? AND i.creator_type = 'user'",
	`UPDATE shopitem SET cid = 0, name = '', description = NULL, type = 'hat', bucks = 0, bits = 0,
		special = 'false', stock = 0, deleted = 1, ugc = 'false', approval_state = 'declined',
		onsale = 'false', originaltitle = NULL, originaldescription = NULL, createdat = '1970-01-01 00:00:00',
		updatedat = '1970-01-01 00:00:00', original_stock = 0, rap = 0, offsale = 'true', transform = NULL
		WHERE cid = ? AND creator_type = 'user'`,
	"DELETE v FROM inventory v JOIN shop s ON s.id = v.item_id WHERE s.creator_id = ?",
	"DELETE FROM shop WHERE creator_id = ?",
	"DELETE FROM registration_ips WHERE user_id = ?",
	`DELETE g FROM message_groups g JOIN message_group_members p ON p.group_id = g.id
		WHERE p.user_id = ? AND NOT EXISTS (
			SELECT 1 FROM message_group_members other WHERE other.group_id = g.id AND other.user_id <> p.user_id
		)`,
	`DELETE t FROM archived_message_threads t JOIN archived_message_members p ON p.thread_id = t.id
		WHERE p.user_id = ? AND NOT EXISTS (
			SELECT 1 FROM archived_message_members other WHERE other.thread_id = t.id AND other.user_id <> p.user_id
		)`,
	"DELETE FROM users WHERE id = ?",
}
