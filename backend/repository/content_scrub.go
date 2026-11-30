package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"wempotexia-frontend/backend/models"
)

var (
	ErrScrubForbidden = errors.New("content scrub forbidden")
	ErrScrubField     = errors.New("invalid scrub field")
	ErrScrubUnchanged = errors.New("no content to scrub")
)

type ScrubField struct {
	Key, Label string
	statement  string
	value      any
}

type ScrubKind struct {
	Key, Label string
	Fields     []ScrubField
}

func scrubText(key, label, table, columns string) ScrubField {
	return ScrubField{key, label, "UPDATE " + table + " SET " + columns + " WHERE id = ?", models.ScrubbedDescription}
}

var ScrubKinds = []ScrubKind{
	{"asset", "Asset", []ScrubField{
		scrubText("title", "Name", "assets", "name = ?"),
		scrubText("body", "Description", "assets", "description = ?"),
		{"files", "Files", "", nil},
	}},
	{"item", "Shop item", []ScrubField{
		scrubText("title", "Name", "shopitem", "name = ?, originaltitle = NULL"),
		scrubText("body", "Description", "shopitem", "description = ?, originaldescription = NULL"),
		{"files", "Model and textures", "UPDATE shopitem SET approval_state = 'declined', onsale = 'false' WHERE id = ? AND approval_state NOT IN ('declined', 'rejected')", nil},
	}},
	{"game", "Game", []ScrubField{
		scrubText("title", "Name", "games", "name = ?"),
		scrubText("body", "Description", "games", "description = ?"),
		{"tags", "Tags", "UPDATE games SET tags = NULL WHERE id = ?", nil},
		{"warnings", "Content warnings", "UPDATE games SET trigger_warnings = NULL WHERE id = ?", nil},
		{"icon", "Icon", "", nil},
		{"thumbnails", "Thumbnails", "", nil},
	}},
	{"clan", "Clan", []ScrubField{
		{"title", "Name and link", "", nil},
		scrubText("body", "Description", "clans", "description = ?"),
		{"tag", "Tag", "UPDATE clans SET tag = NULL WHERE id = ?", nil},
		{"icon", "Icon", "UPDATE clans SET icon = '' WHERE id = ?", nil},
		{"banner", "Banner", "UPDATE clans SET banner = '' WHERE id = ?", nil},
	}},
	{"clan-announcement", "Clan announcement", []ScrubField{
		scrubText("title", "Title", "clan_announcements", "title = ?"),
		scrubText("body", "Text", "clan_announcements", "body = ?"),
	}},
	{"clan-post", "Clan wall post", []ScrubField{scrubText("body", "Text", "clan_wall_posts", "body = ?")}},
	{"thread", "Forum thread", []ScrubField{
		scrubText("title", "Title", "forum_threads", "title = ?"),
		scrubText("body", "Text", "forum_threads", "body = ?"),
		{"images", "Attached images", "DELETE FROM forum_images WHERE thread_id = ? AND reply_id IS NULL", nil},
	}},
	{"reply", "Forum reply", []ScrubField{
		scrubText("body", "Text", "forum_replies", "body = ?"),
		{"images", "Attached images", "DELETE FROM forum_images WHERE reply_id = ?", nil},
	}},
	{"feed", "Worldwide feed post", []ScrubField{
		scrubText("body", "Text", "feed", "status = ?"),
		{"images", "Attached images", "DELETE FROM feed_images WHERE feed_id = ? AND feed_type = 'worldwide'", nil},
	}},
	{"friends-feed", "Friends feed post", []ScrubField{
		scrubText("body", "Text", "ffeed", "status = ?"),
		{"images", "Attached images", "DELETE FROM feed_images WHERE feed_id = ? AND feed_type = 'friends'", nil},
	}},
	{"feed-comment", "Feed comment", []ScrubField{scrubText("body", "Text", "feed_comments", "comment = ?")}},
	{"comment", "Shop or game comment", []ScrubField{scrubText("body", "Text", "comments", "body = ?, original_body = NULL")}},
	{"image", "Community image", []ScrubField{{"files", "Image and all copies attached to posts", "DELETE FROM community_images WHERE id = ?", nil}}},
	{"user", "Profile", []ScrubField{{"banner", "Current profile banner", "UPDATE profile_banners SET status = 'declined', reviewed_at = UTC_TIMESTAMP() WHERE user_id = ? AND status = 'approved'", nil}}},
}

func ContentScrubKind(key string) (ScrubKind, bool) {
	for _, kind := range ScrubKinds {
		if kind.Key == key {
			return kind, true
		}
	}
	return ScrubKind{}, false
}

type ContentScrubTarget struct {
	ReportTarget
	Author string
	Legacy bool
}

func getContentScrubTarget(ctx context.Context, db reportReader, actor *models.User, kind string, id int64, lock string) (ContentScrubTarget, error) {
	if !actor.HasPower(models.PowerModerator) {
		return ContentScrubTarget{}, ErrScrubForbidden
	}
	if _, ok := ContentScrubKind(kind); !ok || id <= 0 {
		return ContentScrubTarget{}, sql.ErrNoRows
	}
	var target ContentScrubTarget
	var err error
	switch kind {
	case "asset":
		err = db.QueryRowContext(ctx, "SELECT uid, name, COALESCE(description, '') FROM assets WHERE id = ?"+lock, id).
			Scan(&target.AuthorID, &target.Title, &target.Body)
	case "image":
		err = db.QueryRowContext(ctx, "SELECT owner_id, name FROM community_images WHERE id = ?"+lock, id).
			Scan(&target.AuthorID, &target.Title)
	default:
		target.ReportTarget, err = readReportTarget(ctx, db, kind, id, 0, lock)
		if err == nil && kind == "item" {
			err = db.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT 1 FROM shopitem WHERE id = ? AND deleted = 0)", id).Scan(&target.Legacy)
		}
	}
	if err != nil {
		return ContentScrubTarget{}, err
	}
	if target.AuthorID <= 0 || actor.ID == target.AuthorID {
		return ContentScrubTarget{}, ErrScrubForbidden
	}
	var authorPower int
	if err := db.QueryRowContext(ctx, "SELECT username, power FROM users WHERE id = ?"+lock, target.AuthorID).Scan(&target.Author, &authorPower); err != nil {
		return ContentScrubTarget{}, err
	}
	if actor.Power <= authorPower {
		return ContentScrubTarget{}, ErrScrubForbidden
	}
	return target, nil
}

func (r *ReportRepository) ContentScrubTarget(ctx context.Context, actor *models.User, kind string, id int64) (ContentScrubTarget, error) {
	return getContentScrubTarget(ctx, r.db, actor, kind, id, "")
}

func (r *ReportRepository) ContentScrubImageIDs(ctx context.Context, kind string, id int64) ([]int64, error) {
	var query string
	switch kind {
	case "thread":
		query = "SELECT DISTINCT image_id FROM forum_images WHERE thread_id = ? AND reply_id IS NULL"
	case "reply":
		query = "SELECT DISTINCT image_id FROM forum_images WHERE reply_id = ?"
	case "feed":
		query = "SELECT DISTINCT image_id FROM feed_images WHERE feed_id = ? AND feed_type = 'worldwide'"
	case "friends-feed":
		query = "SELECT DISTINCT image_id FROM feed_images WHERE feed_id = ? AND feed_type = 'friends'"
	default:
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx, query+" ORDER BY image_id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var imageID int64
		if err := rows.Scan(&imageID); err != nil {
			return nil, err
		}
		ids = append(ids, imageID)
	}
	return ids, rows.Err()
}

func (r *ReportRepository) ContentScrubImage(ctx context.Context, actor *models.User, id int64) (models.ForumImageUpload, error) {
	if _, err := r.ContentScrubTarget(ctx, actor, "image", id); err != nil {
		return models.ForumImageUpload{}, err
	}
	var image models.ForumImageUpload
	err := r.db.QueryRowContext(ctx, "SELECT content_type, content FROM community_images WHERE id = ?", id).
		Scan(&image.ContentType, &image.Content)
	return image, err
}

func (r *ReportRepository) ScrubContent(ctx context.Context, actorID int, kindKey string, id int64, fieldKey, reason string, scrubGameMedia func() error) error {
	kind, ok := ContentScrubKind(kindKey)
	if !ok {
		return ErrScrubField
	}
	var field ScrubField
	for _, option := range kind.Fields {
		if option.Key == fieldKey {
			field = option
			break
		}
	}
	if field.Key == "" {
		return ErrScrubField
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	actor := models.User{ID: actorID}
	const lock = " FOR UPDATE"
	if err := tx.QueryRowContext(ctx, "SELECT power FROM users WHERE id = ?"+lock, actorID).Scan(&actor.Power); err != nil {
		return err
	}
	target, err := getContentScrubTarget(ctx, tx, &actor, kind.Key, id, lock)
	if err != nil {
		return err
	}

	query := field.statement
	var args []any
	if field.value != nil {
		args = append(args, field.value)
	}
	if target.Legacy {
		switch field.Key {
		case "title":
			query = "UPDATE shop SET name = ? WHERE id = ?"
		case "body":
			query = "UPDATE shop SET description = ? WHERE id = ?"
		default:
			return ErrScrubField
		}
	}
	if kind.Key == "asset" && fieldKey == "files" {
		query = "UPDATE assets SET approval_state = 'rejected', reviewer_id = ?, review_note = ?, reviewed_at = UTC_TIMESTAMP() WHERE id = ? AND approval_state <> 'rejected'"
		args = []any{actorID, reason}
	}
	if kind.Key == "clan" && fieldKey == "title" {
		token, err := models.GenerateRandomString(12)
		if err != nil {
			return err
		}
		name := fmt.Sprintf("[ Removed %d-%s ]", id, token)
		query = "UPDATE clans SET name = ?, slug = ? WHERE id = ?"
		args = []any{name, models.ClanSlugify(name)}
	}
	if query != "" {
		result, err := tx.ExecContext(ctx, query, append(args, id)...)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed == 0 {
			return ErrScrubUnchanged
		}
	} else if scrubGameMedia != nil {
		if err := scrubGameMedia(); err != nil {
			return err
		}
	} else {
		return ErrScrubField
	}
	note := fmt.Sprintf("%s #%d / %s", kind.Label, id, field.Label)
	if _, err := insertModHistory(ctx, tx, target.AuthorID, actorID, models.ActionScrubContent, reason, note, models.StatusActive); err != nil {
		return err
	}
	return tx.Commit()
}
