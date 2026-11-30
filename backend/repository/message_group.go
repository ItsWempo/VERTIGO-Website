package repository

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"wempotexia-frontend/backend/models"
)

func (r *MessageRepository) groupSummaries(ctx context.Context, viewer int) ([]models.MessageGroupSummary, error) {
	groups := []models.MessageGroupSummary{}
	rows, err := r.db.QueryContext(ctx, `
		SELECT g.id, g.name,
		       (SELECT COUNT(*) FROM message_group_members other
		        LEFT JOIN account_closures c ON c.user_id = other.user_id
		        WHERE other.group_id = g.id AND c.user_id IS NULL),
		       TIMESTAMPDIFF(MICROSECOND, '1970-01-01', COALESCE(m.created_at, g.created_at)) DIV 1000,
		       COALESCE(m.id, 0), COALESCE(m.sender_id, 0), COALESCE(LEFT(m.body, 160), ''),
		       COALESCE(NULLIF(u.displayname, ''), u.username, ''),
		       COALESCE(TIMESTAMPDIFF(MICROSECOND, '1970-01-01', m.created_at) DIV 1000, 0),
		       EXISTS (SELECT 1 FROM group_messages i
		               WHERE i.thread_id = g.id AND i.id > p.read_id AND i.sender_id <> p.user_id)
		FROM message_group_members p
		JOIN message_groups g ON g.id = p.group_id
		LEFT JOIN group_messages m ON m.id = (SELECT id FROM group_messages
			WHERE thread_id = g.id ORDER BY id DESC LIMIT 1)
		LEFT JOIN users u ON u.id = m.sender_id
		WHERE p.user_id = ?
		ORDER BY COALESCE(m.created_at, g.created_at) DESC, g.id DESC`, viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var group models.MessageGroupSummary
		last := &group.Latest
		if err := rows.Scan(&group.ID, &group.Name, &group.MemberCount, &group.UpdatedAt,
			&last.ID, &last.SenderID, &last.Body, &last.SenderName, &last.CreatedAt, &group.Unread); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

func (r *MessageRepository) CreateGroup(ctx context.Context, owner int, name string, members []int, key []byte) (int64, []int, error) {
	if len(members) < 1 || len(members) >= models.MessageGroupLimit || slices.Contains(members, owner) {
		return 0, nil, ErrMessageContact
	}
	users := append(slices.Clone(members), owner)
	slices.Sort(users)
	if len(slices.Compact(slices.Clone(users))) != len(users) {
		return 0, nil, ErrMessageContact
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	for _, user := range users {
		if err := lockMessageUser(ctx, tx, user); err != nil {
			return 0, nil, err
		}
	}
	var groupID int64
	err = tx.QueryRowContext(ctx, "SELECT id FROM message_groups WHERE created_by = ? AND client_key = ?", owner, key).Scan(&groupID)
	if err == nil {
		return groupID, nil, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, nil, err
	}
	for _, member := range members {
		if err := lockMessageFriendship(ctx, tx, owner, member); err != nil {
			return 0, nil, err
		}
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO message_groups (name, created_by, client_key, created_at)
		VALUES (?, ?, ?, UTC_TIMESTAMP(6))`, name, owner, key)
	if err != nil {
		return 0, nil, err
	}
	groupID, err = result.LastInsertId()
	if err != nil {
		return 0, nil, err
	}
	for i, member := range append([]int{owner}, members...) {
		if _, err := tx.ExecContext(ctx, "INSERT INTO message_group_members (group_id, user_id, slot) VALUES (?, ?, ?)",
			groupID, member, i+1); err != nil {
			return 0, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	return groupID, users, nil
}

func (r *MessageRepository) GroupHistory(ctx context.Context, viewer int, groupID, before, after int64) (models.GroupMessageHistory, error) {
	history := models.GroupMessageHistory{Group: models.MessageGroup{Members: []models.MessageContact{}}}
	err := r.db.QueryRowContext(ctx, `
		SELECT g.id, g.name FROM message_groups g JOIN message_group_members p ON p.group_id = g.id
		WHERE g.id = ? AND p.user_id = ?`, groupID, viewer).Scan(&history.Group.ID, &history.Group.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return history, ErrMessageContact
	}
	if err != nil {
		return history, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT u.id, u.username, COALESCE(NULLIF(u.displayname, ''), u.username)
		FROM message_group_members p JOIN users u ON u.id = p.user_id
		LEFT JOIN account_closures c ON c.user_id = u.id
		WHERE p.group_id = ? AND c.user_id IS NULL ORDER BY p.slot`, groupID)
	if err != nil {
		return history, err
	}
	defer rows.Close()
	for rows.Next() {
		var member models.MessageContact
		if err := rows.Scan(&member.ID, &member.Username, &member.DisplayName); err != nil {
			return history, err
		}
		history.Group.Members = append(history.Group.Members, member)
	}
	if err := rows.Err(); err != nil {
		return history, err
	}
	rows.Close()
	history.MessagePage, err = r.messagePage(ctx, `
		SELECT m.id, m.sender_id, COALESCE(NULLIF(u.displayname, ''), u.username), m.body,
		       TIMESTAMPDIFF(MICROSECOND, '1970-01-01', m.created_at) DIV 1000
		FROM group_messages m JOIN users u ON u.id = m.sender_id WHERE m.thread_id = ?`, groupID, before, after)
	return history, err
}

func lockMessageGroup(ctx context.Context, tx *sql.Tx, groupID int64, user int) error {
	var id int64
	err := tx.QueryRowContext(ctx, "SELECT id FROM message_groups WHERE id = ? FOR UPDATE", groupID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMessageContact
	}
	if err != nil {
		return err
	}
	var member bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM message_group_members
		WHERE group_id = ? AND user_id = ?)`, groupID, user).Scan(&member)
	if err == nil && !member {
		return ErrMessageContact
	}
	return err
}

func (r *MessageRepository) SendGroup(ctx context.Context, sender int, groupID int64, key []byte, body string) ([]int, bool, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	if err := lockMessageUser(ctx, tx, sender); err != nil {
		return nil, false, err
	}
	if err := lockMessageGroup(ctx, tx, groupID, sender); err != nil {
		return nil, false, err
	}
	inserted, err := insertChatMessage(ctx, tx, "group_messages", groupID, sender, key, body)
	if err != nil {
		return nil, false, err
	}
	members, err := messageGroupUsers(ctx, tx, groupID)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return members, inserted, nil
}

func messageGroupUsers(ctx context.Context, tx *sql.Tx, groupID int64) ([]int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT p.user_id FROM message_group_members p
		LEFT JOIN account_closures c ON c.user_id = p.user_id WHERE p.group_id = ? AND c.user_id IS NULL`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var members []int
	for rows.Next() {
		var user int
		if err := rows.Scan(&user); err != nil {
			return nil, err
		}
		members = append(members, user)
	}
	return members, rows.Err()
}

func (r *MessageRepository) MarkGroupRead(ctx context.Context, viewer int, groupID, through int64) (bool, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE message_group_members p
		JOIN group_messages m ON m.thread_id = p.group_id AND m.id = ?
		SET p.read_id = m.id WHERE p.user_id = ? AND p.group_id = ? AND m.id > p.read_id`,
		through, viewer, groupID)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}

func (r *MessageRepository) LeaveGroup(ctx context.Context, viewer int, groupID int64) ([]int, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := lockMessageGroup(ctx, tx, groupID, viewer); err != nil {
		return nil, err
	}
	members, err := messageGroupUsers(ctx, tx, groupID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM message_group_members WHERE group_id = ? AND user_id = ?", groupID, viewer); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM message_groups WHERE id = ?
		AND NOT EXISTS (SELECT 1 FROM message_group_members WHERE group_id = ?)`, groupID, groupID); err != nil {
		return nil, err
	}
	return members, tx.Commit()
}
