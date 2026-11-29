package repository

import (
	"context"
	"database/sql"
	"errors"
)

type SubmissionFilterRepository struct {
	db *sql.DB
}

func NewSubmissionFilterRepository(db *sql.DB) *SubmissionFilterRepository {
	return &SubmissionFilterRepository{db: db}
}

func (r *SubmissionFilterRepository) Enabled(ctx context.Context) (bool, error) {
	var enabled bool
	err := r.db.QueryRowContext(ctx, "SELECT enabled FROM submission_filter_settings WHERE id = 1").Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return enabled, err
}

func (r *SubmissionFilterRepository) SetEnabled(ctx context.Context, enabled bool) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO submission_filter_settings (id, enabled)
		VALUES (1, ?) ON DUPLICATE KEY UPDATE enabled = ?`, enabled, enabled)
	return err
}
