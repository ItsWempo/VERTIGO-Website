package repository

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"wempotexia-frontend/backend/config"
	"wempotexia-frontend/backend/models"
)

var ErrMessageContact = errors.New("conversation unavailable")
var ErrMessageRateLimit = errors.New("message rate limit exceeded")

const MessageSendInterval = time.Second

type MessageRepository struct {
	db *sql.DB
}

func NewMessageRepository(db *sql.DB) *MessageRepository {
	return &MessageRepository{db: db}
}

func (r *MessageRepository) Inbox(ctx context.Context, viewer int) (models.MessageInbox, error) {
	inbox := models.MessageInbox{
		Contacts:      []models.MessageContact{},
		Conversations: []models.MessageConversation{},
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT u.id, u.username, COALESCE(NULLIF(u.displayname, ''), u.username), p.can_send,
		       COALESCE(m.id, 0), COALESCE(m.sender_id, 0), COALESCE(LEFT(m.body, 160), ''),
		       COALESCE(TIMESTAMPDIFF(MICROSECOND, '1970-01-01', m.created_at) DIV 1000, 0),
		       EXISTS (SELECT 1 FROM direct_messages i WHERE i.thread_id = t.id AND i.sender_id = u.id
		               AND i.id > IF(t.user_low = ?, t.read_low, t.read_high))
		FROM (
			SELECT peer_id, MAX(can_send) AS can_send
			FROM (
				SELECT fid AS peer_id, 1 AS can_send FROM friends WHERE uid = ? AND state = 'accepted'
				UNION ALL SELECT uid, 1 FROM friends WHERE fid = ? AND state = 'accepted'
				UNION ALL SELECT user_high, 0 FROM message_threads WHERE user_low = ?
				UNION ALL SELECT user_low, 0 FROM message_threads WHERE user_high = ?
			) peers GROUP BY peer_id
		) p
		JOIN users u ON u.id = p.peer_id
		LEFT JOIN account_closures c ON c.user_id = u.id
		LEFT JOIN message_threads t ON t.user_low = LEAST(?, u.id) AND t.user_high = GREATEST(?, u.id)
		LEFT JOIN direct_messages m ON m.id = (SELECT id FROM direct_messages WHERE thread_id = t.id ORDER BY id DESC LIMIT 1)
		WHERE c.user_id IS NULL AND u.id <> ?
		ORDER BY m.id DESC, u.username`, viewer, viewer, viewer, viewer, viewer, viewer, viewer, viewer)
	if err != nil {
		return inbox, err
	}
	defer rows.Close()
	for rows.Next() {
		var item models.MessageConversation
		err := rows.Scan(&item.ID, &item.Username, &item.DisplayName, &item.CanSend,
			&item.Latest.ID, &item.Latest.SenderID, &item.Latest.Body, &item.Latest.CreatedAt, &item.Unread)
		if err != nil {
			return inbox, err
		}
		if item.CanSend {
			inbox.Contacts = append(inbox.Contacts, item.MessageContact)
		}
		if item.Latest.ID != 0 {
			inbox.Conversations = append(inbox.Conversations, item)
		}
	}
	if err := rows.Err(); err != nil {
		return inbox, err
	}
	rows.Close()
	inbox.Groups, err = r.groupSummaries(ctx, viewer)
	if err != nil {
		return inbox, err
	}
	inbox.Archived, err = r.archivedThreads(ctx, viewer)
	return inbox, err
}

func (r *MessageRepository) UnreadCount(ctx context.Context, viewer int) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM (
			SELECT id, user_high AS peer_id, read_low AS read_id FROM message_threads WHERE user_low = ?
			UNION ALL SELECT id, user_low, read_high FROM message_threads WHERE user_high = ?
		) t
		LEFT JOIN account_closures c ON c.user_id = t.peer_id
		WHERE c.user_id IS NULL AND EXISTS (
			SELECT 1 FROM direct_messages m WHERE m.thread_id = t.id AND m.sender_id = t.peer_id AND m.id > t.read_id
		)`, viewer, viewer).Scan(&count)
	if err != nil {
		return 0, err
	}
	var groups int
	err = r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM message_group_members p WHERE p.user_id = ? AND EXISTS (
			SELECT 1 FROM group_messages m
			WHERE m.thread_id = p.group_id AND m.id > p.read_id AND m.sender_id <> p.user_id
		)`, viewer).Scan(&groups)
	count += groups
	return count, err
}

func (r *MessageRepository) History(ctx context.Context, viewer, peer int, before, after int64) (models.MessageHistory, error) {
	history := models.MessageHistory{MessagePage: models.MessagePage{Messages: []models.ChatMessage{}}}
	contact := &history.Contact
	var threadID int64
	err := r.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, COALESCE(NULLIF(u.displayname, ''), u.username), COALESCE(t.id, 0),
		       EXISTS (SELECT 1 FROM friends WHERE state = 'accepted' AND
		               ((uid = ? AND fid = u.id) OR (fid = ? AND uid = u.id)))
		FROM users u
		LEFT JOIN account_closures c ON c.user_id = u.id
		LEFT JOIN message_threads t ON t.user_low = ? AND t.user_high = ?
		WHERE u.id = ? AND c.user_id IS NULL`, viewer, viewer, min(viewer, peer), max(viewer, peer), peer).
		Scan(&contact.ID, &contact.Username, &contact.DisplayName, &threadID, &contact.CanSend)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !contact.CanSend && threadID == 0) {
		return history, ErrMessageContact
	}
	if err != nil || threadID == 0 {
		return history, err
	}
	history.MessagePage, err = r.messagePage(ctx, `
		SELECT m.id, m.sender_id, '', m.body, TIMESTAMPDIFF(MICROSECOND, '1970-01-01', m.created_at) DIV 1000
		FROM direct_messages m WHERE m.thread_id = ?`, threadID, before, after)
	return history, err
}

func (r *MessageRepository) messagePage(ctx context.Context, query string, threadID, before, after int64) (models.MessagePage, error) {
	page := models.MessagePage{Messages: []models.ChatMessage{}}
	const pageSize = 40
	args := []any{threadID}
	switch {
	case after > 0:
		query += " AND m.id > ? ORDER BY m.id ASC"
		args = append(args, after)
	case before > 0:
		query += " AND m.id < ? ORDER BY m.id DESC"
		args = append(args, before)
	default:
		query += " ORDER BY m.id DESC"
	}
	rows, err := r.db.QueryContext(ctx, query+" LIMIT ?", append(args, pageSize+1)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var message models.ChatMessage
		if err := rows.Scan(&message.ID, &message.SenderID, &message.SenderName, &message.Body, &message.CreatedAt); err != nil {
			return page, err
		}
		page.Messages = append(page.Messages, message)
	}
	page.More = len(page.Messages) > pageSize
	if page.More {
		page.Messages = page.Messages[:pageSize]
	}
	if after == 0 {
		slices.Reverse(page.Messages)
	}
	return page, rows.Err()
}

func (r *MessageRepository) Send(ctx context.Context, sender, recipient int, key []byte, body string) (bool, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	low, high := min(sender, recipient), max(sender, recipient)
	for _, user := range []int{low, high} {
		if err := lockMessageUser(ctx, tx, user); err != nil {
			return false, err
		}
	}
	if err := lockMessageFriendship(ctx, tx, sender, recipient); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO message_threads (user_low, user_high) VALUES (?, ?)
		ON DUPLICATE KEY UPDATE id = LAST_INSERT_ID(id)`, low, high)
	if err != nil {
		return false, err
	}
	threadID, err := result.LastInsertId()
	if err != nil {
		return false, err
	}
	inserted, err := insertChatMessage(ctx, tx, "direct_messages", threadID, sender, key, body)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return inserted, nil
}

func lockMessageUser(ctx context.Context, tx *sql.Tx, user int) error {
	var id int
	err := tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id = ? FOR UPDATE", user).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMessageContact
	}
	if err != nil {
		return err
	}
	var closing bool
	err = tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM account_closures WHERE user_id = ?)", user).Scan(&closing)
	if err == nil && closing {
		return ErrMessageContact
	}
	return err
}

func lockMessageFriendship(ctx context.Context, tx *sql.Tx, sender, recipient int) error {
	var id int
	err := tx.QueryRowContext(ctx, `SELECT id FROM friends WHERE state = 'accepted'
		AND ((uid = ? AND fid = ?) OR (fid = ? AND uid = ?)) ORDER BY id LIMIT 1 FOR UPDATE`,
		sender, recipient, sender, recipient).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMessageContact
	}
	return err
}

func insertChatMessage(ctx context.Context, tx *sql.Tx, table string, threadID int64, sender int, key []byte, body string) (bool, error) {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+`
		WHERE thread_id = ? AND sender_id = ? AND client_key = ?)`, threadID, sender, key).Scan(&exists); err != nil || exists {
		return false, err
	}
	rateLimitsEnabled := !config.RateLimitsDisabled()
	if rateLimitsEnabled {
		var limited bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM message_send_limits
			WHERE user_id = ? AND last_sent_at > TIMESTAMPADD(MICROSECOND, ?, UTC_TIMESTAMP(6)))`,
			sender, -MessageSendInterval.Microseconds()).Scan(&limited); err != nil {
			return false, err
		}
		if limited {
			return false, ErrMessageRateLimit
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO `+table+` (thread_id, sender_id, client_key, body, created_at)
		VALUES (?, ?, ?, ?, UTC_TIMESTAMP(6))`, threadID, sender, key, body); err != nil {
		return false, err
	}
	if !rateLimitsEnabled {
		return true, nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO message_send_limits (user_id, last_sent_at) VALUES (?, UTC_TIMESTAMP(6))
		ON DUPLICATE KEY UPDATE last_sent_at = VALUES(last_sent_at)`, sender)
	return err == nil, err
}

func (r *MessageRepository) MarkRead(ctx context.Context, viewer, peer int, through int64) (bool, error) {
	column := "read_low"
	if viewer > peer {
		column = "read_high"
	}
	result, err := r.db.ExecContext(ctx, `
		UPDATE message_threads t
		JOIN direct_messages m ON m.thread_id = t.id AND m.id = ?
		LEFT JOIN account_closures c ON c.user_id = ?
		SET t.`+column+` = m.id
		WHERE t.user_low = ? AND t.user_high = ? AND c.user_id IS NULL AND t.`+column+` < m.id`,
		through, peer, min(viewer, peer), max(viewer, peer))
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}

func (r *AccountRepository) EraseClosedAccountMessages(ctx context.Context, cutoff time.Time) error {
	for _, table := range []string{"direct_messages", "group_messages", "archived_messages"} {
		if _, err := r.db.ExecContext(ctx, `DELETE m FROM `+table+` m JOIN account_closures c ON c.user_id = m.sender_id
			WHERE c.closed_at <= ?`, cutoff.UTC().Format(accountDateTime)); err != nil {
			return err
		}
	}
	return nil
}
