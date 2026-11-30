package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"wempotexia-frontend/backend/models"
)

type ModHistoryRepository struct {
	db *sql.DB
}

var (
	ErrBanForbidden  = errors.New("You cannot ban this user")
	ErrAlreadyBanned = errors.New("This user is already banned")
)

const activeBanCondition = `m.action_type = 'ban' AND m.status = 'active' AND (m.expires_at IS NULL OR m.expires_at > UTC_TIMESTAMP())`

const moderationStatus = `CASE WHEN m.action_type = 'ban' AND m.status = 'active' AND m.expires_at <= UTC_TIMESTAMP()
	THEN 'expired' ELSE m.status END`

const modHistorySelect = `SELECT m.id, m.uid, COALESCE(m.admin_id, 0), COALESCE(u.username, 'System'), COALESCE(u.power, 0),
       m.action_type, m.reason, m.note, ` + moderationStatus + `, m.creation_date,
       TIMESTAMPDIFF(SECOND, '1970-01-01', m.expires_at), COALESCE(tu.username, '')
       FROM modhist m
       LEFT JOIN users u ON m.admin_id = u.id
       LEFT JOIN users tu ON m.uid = tu.id`

type moderationExpiry struct{ *sql.NullTime }

func (e moderationExpiry) Scan(value any) error {
	var seconds sql.NullInt64
	if err := seconds.Scan(value); err != nil {
		return err
	}
	if seconds.Valid {
		*e.NullTime = sql.NullTime{Time: time.Unix(seconds.Int64, 0).UTC(), Valid: true}
	} else {
		*e.NullTime = sql.NullTime{}
	}
	return nil
}

func scanModHistory(row interface{ Scan(...any) error }) (*models.ModHistory, error) {
	var entry models.ModHistory
	err := row.Scan(&entry.ID, &entry.UID, &entry.AdminID, &entry.AdminName, &entry.AdminPower,
		&entry.ActionType, &entry.Reason, &entry.Note, &entry.Status, &entry.CreationDate,
		moderationExpiry{&entry.ExpiresAt}, &entry.TargetName)
	return &entry, err
}

func NewModHistoryRepository(db *sql.DB) *ModHistoryRepository {
	return &ModHistoryRepository{db: db}
}

func (r *ModHistoryRepository) GetByUserID(userID int) ([]*models.ModHistory, error) {
	if r.db == nil {
		return nil, nil
	}

	rows, err := r.db.Query(modHistorySelect+` WHERE m.uid = ? ORDER BY m.creation_date DESC, m.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []*models.ModHistory
	for rows.Next() {
		entry, err := scanModHistory(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, entry)
	}

	return list, rows.Err()
}

func (r *ModHistoryRepository) GetByID(id int) (*models.ModHistory, error) {
	if r.db == nil {
		return nil, errors.New("database connection is offline")
	}

	entry, err := scanModHistory(r.db.QueryRow(modHistorySelect+` WHERE m.id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return entry, nil
}

func (r *ModHistoryRepository) GetAll(limit, offset int) ([]*models.ModHistory, int, error) {
	if r.db == nil {
		return nil, 0, errors.New("database connection is offline")
	}

	var total int
	if err := r.db.QueryRow("SELECT COUNT(*) FROM modhist").Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := r.db.Query(modHistorySelect+` ORDER BY m.creation_date DESC, m.id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var list []*models.ModHistory
	for rows.Next() {
		entry, err := scanModHistory(rows)
		if err != nil {
			return nil, 0, err
		}
		list = append(list, entry)
	}

	return list, total, rows.Err()
}

func (r *ModHistoryRepository) Ban(ctx context.Context, adminID, targetID int, reason string, hours int) error {
	if r.db == nil {
		return errors.New("database connection is offline")
	}
	if adminID == targetID {
		return ErrBanForbidden
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var adminPower, targetPower int
	if err := tx.QueryRowContext(ctx, "SELECT power FROM users WHERE id = ? FOR UPDATE", adminID).Scan(&adminPower); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "SELECT power FROM users WHERE id = ? FOR UPDATE", targetID).Scan(&targetPower); err != nil {
		return err
	}
	if adminPower < models.PowerModerator || adminPower <= targetPower {
		return ErrBanForbidden
	}
	var banned bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM modhist m WHERE m.uid = ? AND `+activeBanCondition+`)`, targetID).Scan(&banned); err != nil {
		return err
	}
	if banned {
		return ErrAlreadyBanned
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO modhist (uid, admin_id, action_type, reason, status, creation_date, expires_at)
		VALUES (?, ?, ?, ?, ?, UTC_TIMESTAMP(), DATE_ADD(UTC_TIMESTAMP(), INTERVAL ? HOUR))`,
		targetID, adminID, models.ActionBan, reason, models.StatusActive, hours)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *ModHistoryRepository) RetractBan(id, userID int) error {
	res, err := r.db.Exec(`UPDATE modhist m SET m.status = ? WHERE m.id = ? AND m.uid = ? AND `+activeBanCondition,
		models.StatusRetracted, id, userID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return errors.New("This ban is no longer active")
	}
	return nil
}

func (r *ModHistoryRepository) Create(uid, adminID int, actionType, reason, note, status string) (int, error) {
	if r.db == nil {
		return 0, errors.New("database connection is offline")
	}

	return insertModHistory(context.Background(), r.db, uid, adminID, actionType, reason, note, status)
}

func insertModHistory(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, uid, adminID int, actionType, reason, note, status string) (int, error) {
	if status == "" {
		status = models.StatusActive
	}

	var noteArg any
	if note != "" {
		noteArg = note
	}

	res, err := db.ExecContext(ctx,
		`INSERT INTO modhist (uid, admin_id, action_type, reason, note, status, creation_date) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		uid, adminID, actionType, reason, noteArg, status, time.Now(),
	)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, nil
	}
	return int(id), nil
}

func (r *ModHistoryRepository) UpdateStatus(id int, status string) error {
	if r.db == nil {
		return errors.New("database connection is offline")
	}
	_, err := r.db.Exec(`UPDATE modhist SET status = ? WHERE id = ?`, status, id)
	return err
}
