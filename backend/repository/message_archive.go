package repository

import (
	"context"
	"database/sql"
	"errors"

	"wempotexia-frontend/backend/models"
)

const archivedMessageSender = `
	COALESCE(m.sender_id, IF(m.is_system, 0, -1)),
	COALESCE(NULLIF(u.displayname, ''), u.username, IF(m.is_system, 'Wempotexia System', 'Deleted user'))`

func (r *MessageRepository) archivedThreads(ctx context.Context, viewer int) ([]models.ArchivedMessageThread, error) {
	threads := []models.ArchivedMessageThread{}
	rows, err := r.db.QueryContext(ctx, `
		SELECT t.id, t.title, TIMESTAMPDIFF(MICROSECOND, '1970-01-01', t.updated_at) DIV 1000,
		       m.id, `+archivedMessageSender+`, LEFT(m.body, 160),
		       TIMESTAMPDIFF(MICROSECOND, '1970-01-01', m.created_at) DIV 1000
		FROM archived_message_members p
		JOIN archived_message_threads t ON t.id = p.thread_id
		JOIN archived_messages m ON m.id = (
			SELECT id FROM archived_messages WHERE thread_id = t.id ORDER BY id DESC LIMIT 1
		)
		LEFT JOIN users u ON u.id = m.sender_id
		WHERE p.user_id = ?
		ORDER BY t.updated_at DESC, t.id DESC`, viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t models.ArchivedMessageThread
		if err := rows.Scan(&t.ID, &t.Title, &t.UpdatedAt, &t.Latest.ID, &t.Latest.SenderID,
			&t.Latest.SenderName, &t.Latest.Body, &t.Latest.CreatedAt); err != nil {
			return nil, err
		}
		threads = append(threads, t)
	}
	return threads, rows.Err()
}

func (r *MessageRepository) ArchivedHistory(ctx context.Context, viewer int, threadID, before int64) (models.ArchivedMessageHistory, error) {
	var history models.ArchivedMessageHistory
	err := r.db.QueryRowContext(ctx, `
		SELECT t.title FROM archived_message_members p
		JOIN archived_message_threads t ON t.id = p.thread_id
		WHERE p.user_id = ? AND p.thread_id = ?
		  AND EXISTS (SELECT 1 FROM archived_messages m WHERE m.thread_id = t.id)`,
		viewer, threadID).Scan(&history.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return history, ErrMessageContact
	}
	if err != nil {
		return history, err
	}
	history.MessagePage, err = r.messagePage(ctx, `
		SELECT m.id, `+archivedMessageSender+`, m.body,
		       TIMESTAMPDIFF(MICROSECOND, '1970-01-01', m.created_at) DIV 1000
		FROM archived_messages m LEFT JOIN users u ON u.id = m.sender_id WHERE m.thread_id = ?`, threadID, before, 0)
	return history, err
}
