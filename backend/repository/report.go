package repository

import (
	"context"
	"database/sql"
	"errors"

	"wempotexia-frontend/backend/config"
	"wempotexia-frontend/backend/models"
)

var (
	ErrReportCooldown = errors.New("report cooldown")
	ErrReportChanged  = errors.New("report already changed")
	ErrReportAction   = errors.New("report action unavailable")
)

type Report struct {
	ID             int64
	ReporterID     int
	Reporter       string
	TargetType     string
	TargetID       int64
	LegacyID       int64
	LegacyTargetID int64
	Reason         string
	Details        string
	Date           string
	Reviewer       string
}

type ReportTarget struct {
	AuthorID int
	Title    string
	Body     string
	ParentID int64
	Section  string
}

type ReportRepository struct{ db *sql.DB }

func NewReportRepository(db *sql.DB) *ReportRepository { return &ReportRepository{db: db} }

type reportQuery struct {
	columns, tables, where, access string
}

const reportFriendAccess = `(f.userid = viewer.id OR EXISTS (
	SELECT 1 FROM friends WHERE state = 'accepted'
	AND ((uid = viewer.id AND fid = f.userid) OR (fid = viewer.id AND uid = f.userid))
))`

const reportClanAccess = `(cl.approval_only = 0 OR cl.owner_id = viewer.id
	OR EXISTS (SELECT 1 FROM clan_members WHERE clan_id = cl.id AND user_id = viewer.id)
	OR EXISTS (SELECT 1 FROM users WHERE id = viewer.id AND power >= 1))`

const reportGameAccess = "g.locked = 0 AND (g.private = 0 OR g.creatorid = viewer.id)"
const reportItemAccess = "(i.approval_state = 'approved' OR (i.creator_type = 'user' AND i.cid = viewer.id))"

var reportQueries = map[string]reportQuery{
	"user": {"u.id, u.username, u.description, 0, ''", "users u", "u.id = ?", "TRUE"},
	"item": {"COALESCE(IF(i.creator_type = 'clan', cl.owner_id, i.cid), 0), i.name, COALESCE(i.description, ''), 0, ''",
		"shopitem i LEFT JOIN clans cl ON i.creator_type = 'clan' AND cl.id = i.cid",
		"i.id = ? AND i.deleted = 0", reportItemAccess},
	"game": {"COALESCE(g.creatorid, 0), g.name, COALESCE(g.description, ''), 0, ''",
		"games g", "g.id = ?", reportGameAccess},
	"thread": {"t.user_id, t.title, t.body, 0, ''", "forum_threads t", "t.id = ?", "TRUE"},
	"reply": {"r.user_id, t.title, r.body, t.id, ''",
		"forum_replies r JOIN forum_threads t ON t.id = r.thread_id", "r.id = ?", "TRUE"},
	"feed": {"f.user_id, '', f.status, f.id, 'worldwide'", "feed f", "f.id = ? AND f.removed = 'false'",
		reportFeedContent("worldwide")},
	"friends-feed": {"f.userid, '', f.status, f.id, 'friends'", "ffeed f", "f.id = ? AND f.removed = 'false'",
		reportFriendAccess + " AND " + reportFeedContent("friends")},
	"feed-comment": {"c.user_id, '', c.comment, c.feed_id, c.feed_type",
		`feed_comments c
		LEFT JOIN feed w ON c.feed_type = 'worldwide' AND w.id = c.feed_id AND w.removed = 'false'
		LEFT JOIN ffeed f ON c.feed_type = 'friends' AND f.id = c.feed_id AND f.removed = 'false'`,
		"c.id = ? AND c.removed = 'false' AND (w.id IS NOT NULL OR f.id IS NOT NULL)",
		"(w.id IS NOT NULL OR (f.id IS NOT NULL AND " + reportFriendAccess + "))"},
	"comment": {"c.user_id, '', c.body, c.target_id, c.target_type",
		`comments c
		LEFT JOIN comments p ON p.id = c.parent_id
		LEFT JOIN shopitem i ON c.target_type = 'shop' AND i.id = c.target_id AND i.deleted = 0
		LEFT JOIN shop s ON c.target_type = 'shop' AND s.id = c.target_id AND i.id IS NULL
		LEFT JOIN games g ON c.target_type = 'game' AND g.id = c.target_id`,
		"c.id = ? AND c.removed = 0 AND (c.parent_id IS NULL OR p.removed = 0) AND (g.id IS NOT NULL OR i.id IS NOT NULL OR s.id IS NOT NULL)",
		"(s.id IS NOT NULL OR (g.id IS NOT NULL AND " + reportGameAccess + ") OR (i.id IS NOT NULL AND " + reportItemAccess + "))"},
	"clan": {"cl.owner_id, cl.name, cl.description, cl.id, ''", "clans cl", "cl.id = ?", "TRUE"},
	"clan-post": {"p.user_id, cl.name, p.body, cl.id, ''",
		"clan_wall_posts p JOIN clans cl ON cl.id = p.clan_id", "p.id = ?", reportClanAccess},
	"clan-announcement": {"p.user_id, p.title, p.body, cl.id, ''",
		"clan_announcements p JOIN clans cl ON cl.id = p.clan_id", "p.id = ?", reportClanAccess},
	"message": {"m.sender_id, '', m.body, 0, ''",
		"direct_messages m JOIN message_threads t ON t.id = m.thread_id",
		"m.id = ?", "viewer.id IN (t.user_low, t.user_high)"},
	"group-message": {"m.sender_id, '', m.body, 0, ''", "group_messages m", "m.id = ?",
		"EXISTS (SELECT 1 FROM message_group_members WHERE group_id = m.thread_id AND user_id = viewer.id)"},
	"archived-message": {"COALESCE(m.sender_id, 0), '', m.body, 0, ''", "archived_messages m", "m.id = ? AND m.is_system = 0",
		"EXISTS (SELECT 1 FROM archived_message_members WHERE thread_id = m.thread_id AND user_id = viewer.id)"},
}

func reportFeedContent(feedType string) string {
	return `(f.status <> '' OR EXISTS (
		SELECT 1 FROM feed_images img JOIN community_images a ON a.id = img.image_id
		WHERE img.feed_id = f.id AND img.feed_type = '` + feedType + `' AND a.approved = TRUE
	))`
}

type reportReader interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func findReportTarget(ctx context.Context, db reportReader, kind string, id int64, viewerID int) (ReportTarget, error) {
	return readReportTarget(ctx, db, kind, id, viewerID, "")
}

func readReportTarget(ctx context.Context, db reportReader, kind string, id int64, viewerID int, lock string) (ReportTarget, error) {
	q, ok := reportQueries[kind]
	if !ok || id <= 0 {
		return ReportTarget{}, sql.ErrNoRows
	}
	query := "SELECT " + q.columns + " FROM " + q.tables + " WHERE " + q.where
	args := []any{id}
	if viewerID > 0 {
		query = "SELECT " + q.columns + " FROM " + q.tables +
			" CROSS JOIN (SELECT ? AS id) viewer WHERE " + q.where + " AND (" + q.access + ")"
		args = []any{viewerID, id}
	}
	var target ReportTarget
	err := db.QueryRowContext(ctx, query+lock, args...).Scan(&target.AuthorID, &target.Title, &target.Body, &target.ParentID, &target.Section)
	if kind == "item" && errors.Is(err, sql.ErrNoRows) {
		err = db.QueryRowContext(ctx, `SELECT COALESCE(s.creator_id, 0), s.name, COALESCE(s.description, '')
			FROM shop s WHERE s.id = ? AND NOT EXISTS (SELECT 1 FROM shopitem i WHERE i.id = s.id AND i.deleted = 0)`+lock, id).
			Scan(&target.AuthorID, &target.Title, &target.Body)
	}
	return target, err
}

func (r *ReportRepository) Submit(ctx context.Context, reporterID int, kind string, targetID int64, reason, details string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var reporter int
	if err := tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id = ? FOR UPDATE", reporterID).Scan(&reporter); err != nil {
		return err
	}
	target, err := findReportTarget(ctx, tx, kind, targetID, reporter)
	if err != nil {
		return err
	}
	if target.AuthorID == reporter {
		return sql.ErrNoRows
	}
	var pending, recent bool
	err = tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM reports WHERE reporter_id = ? AND target_type = ? AND target_id = ? AND status = 'pending'),
		(? AND EXISTS(SELECT 1 FROM reports WHERE reporter_id = ? AND created_at > UTC_TIMESTAMP(6) - INTERVAL 1 MINUTE))`,
		reporter, kind, targetID, !config.RateLimitsDisabled(), reporter).Scan(&pending, &recent)
	if err != nil || pending {
		return err
	}
	if recent {
		return ErrReportCooldown
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO reports (reporter_id, target_type, target_id, reason, details)
		VALUES (?, ?, ?, ?, ?)`, reporter, kind, targetID, reason, details); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *ReportRepository) List(ctx context.Context, status string, before int64, limit int) ([]Report, error) {
	query := `SELECT r.id, r.reporter_id, COALESCE(u.username, ''), r.target_type, COALESCE(r.target_id, 0),
		COALESCE(r.legacy_id, 0), COALESCE(r.legacy_target_id, 0), r.reason, r.details,
		DATE_FORMAT(r.created_at, '%b %e, %Y %H:%i'), COALESCE(a.username, '')
		FROM reports r LEFT JOIN users u ON u.id = r.reporter_id LEFT JOIN users a ON a.id = r.reviewer_id
		WHERE r.status = ?`
	args := []any{status}
	if before > 0 {
		query += " AND r.id < ?"
		args = append(args, before)
	}
	rows, err := r.db.QueryContext(ctx, query+" ORDER BY r.id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var reports []Report
	for rows.Next() {
		var item Report
		if err := rows.Scan(&item.ID, &item.ReporterID, &item.Reporter, &item.TargetType, &item.TargetID,
			&item.LegacyID, &item.LegacyTargetID, &item.Reason, &item.Details, &item.Date, &item.Reviewer); err != nil {
			return nil, err
		}
		reports = append(reports, item)
	}
	return reports, rows.Err()
}

func (r *ReportRepository) GetTarget(ctx context.Context, kind string, id int64) (ReportTarget, error) {
	return findReportTarget(ctx, r.db, kind, id, 0)
}

const reportFeedImageJoin = ` FROM reports r
	JOIN feed_images img ON img.feed_id = r.target_id
		AND ((r.target_type = 'feed' AND img.feed_type = 'worldwide')
			OR (r.target_type = 'friends-feed' AND img.feed_type = 'friends'))
	JOIN community_images a ON a.id = img.image_id AND a.approved = TRUE
	WHERE r.id = ?`

func (r *ReportRepository) FeedImageIDs(ctx context.Context, reportID int64) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT img.id"+reportFeedImageJoin+" ORDER BY img.id", reportID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *ReportRepository) FeedImage(ctx context.Context, reportID, imageID int64) (models.ForumImageUpload, error) {
	var image models.ForumImageUpload
	err := r.db.QueryRowContext(ctx, "SELECT a.content_type, a.content"+reportFeedImageJoin+" AND img.id = ?",
		reportID, imageID).Scan(&image.ContentType, &image.Content)
	return image, err
}

var reportRemoval = map[string]string{
	"feed":         "UPDATE feed SET removed = 'true' WHERE id = ? AND removed = 'false'",
	"friends-feed": "UPDATE ffeed SET removed = 'true' WHERE id = ? AND removed = 'false'",
	"feed-comment": "UPDATE feed_comments SET removed = 'true' WHERE id = ? AND removed = 'false'",
	"comment":      "UPDATE comments SET removed = 1 WHERE id = ? AND removed = 0",
}

func CanRemoveReportedContent(kind string) bool { return reportRemoval[kind] != "" }

func (r *ReportRepository) Resolve(ctx context.Context, id int64, admin *models.User, action string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var status, kind string
	var targetID int64
	err = tx.QueryRowContext(ctx, "SELECT status, target_type, COALESCE(target_id, 0) FROM reports WHERE id = ? FOR UPDATE", id).
		Scan(&status, &kind, &targetID)
	if err != nil {
		return err
	}
	nextStatus := "reviewed"
	switch action {
	case "review", "dismiss", "remove":
		if status != "pending" {
			return ErrReportChanged
		}
		if action == "dismiss" {
			nextStatus = "dismissed"
		}
	case "reopen":
		if status == "pending" {
			return ErrReportChanged
		}
		_, err := tx.ExecContext(ctx, "UPDATE reports SET status = 'pending', reviewer_id = NULL, reviewed_at = NULL WHERE id = ?", id)
		if err != nil {
			return err
		}
		return tx.Commit()
	default:
		return ErrReportAction
	}
	if action == "remove" {
		query := reportRemoval[kind]
		if query == "" || !admin.HasPower(models.PowerModerator) {
			return ErrReportAction
		}
		target, err := findReportTarget(ctx, tx, kind, targetID, 0)
		if err != nil {
			return err
		}
		if target.AuthorID <= 0 || target.AuthorID == admin.ID {
			return ErrReportAction
		}
		var power int
		if err := tx.QueryRowContext(ctx, "SELECT power FROM users WHERE id = ? FOR UPDATE", target.AuthorID).Scan(&power); err != nil {
			return err
		}
		if power >= admin.Power {
			return ErrReportAction
		}
		result, err := tx.ExecContext(ctx, query, targetID)
		if err != nil {
			return err
		}
		if changed, err := result.RowsAffected(); err != nil {
			return err
		} else if changed == 0 {
			return ErrReportChanged
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reports SET status = ?, reviewer_id = ?, reviewed_at = UTC_TIMESTAMP(6)
		WHERE id = ?`, nextStatus, admin.ID, id); err != nil {
		return err
	}
	return tx.Commit()
}
