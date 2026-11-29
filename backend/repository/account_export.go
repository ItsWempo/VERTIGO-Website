package repository

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

var ErrAccountUnavailable = errors.New("account is unavailable")

type AccountFiles struct {
	UserID   int
	Username string
	Entries  []AccountFileOwner
}

type AccountFileOwner struct {
	Kind  string
	ID    int
	Value string
}

func readAccountFiles(ctx context.Context, tx *sql.Tx, id int) (AccountFiles, error) {
	files := AccountFiles{UserID: id}
	if err := tx.QueryRowContext(ctx, "SELECT username FROM users WHERE id = ?", id).Scan(&files.Username); err != nil {
		return files, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT 'game', id, '' FROM games WHERE creatorid = ?
		UNION ALL SELECT 'shop', id, type FROM shopitem WHERE cid = ? AND creator_type = 'user'
		UNION ALL SELECT 'banner', id, '' FROM profile_banners WHERE user_id = ?
		UNION ALL SELECT 'outfit', id, '' FROM outfits WHERE user_id = ?
		UNION ALL SELECT 'asset', id, '' FROM assets WHERE uid = ?
		UNION ALL SELECT 'clan', id, COALESCE(icon, '') FROM clans WHERE owner_id = ?
		UNION ALL SELECT 'clan', id, COALESCE(banner, '') FROM clans WHERE owner_id = ?
		UNION ALL SELECT 'clan', id, COALESCE(icon_pending, '') FROM clans WHERE owner_id = ?
		UNION ALL SELECT 'clan', id, COALESCE(banner_pending, '') FROM clans WHERE owner_id = ?`, id, id, id, id, id, id, id, id, id)
	if err != nil {
		return files, err
	}
	defer rows.Close()
	for rows.Next() {
		var entry AccountFileOwner
		if err := rows.Scan(&entry.Kind, &entry.ID, &entry.Value); err != nil {
			return files, err
		}
		files.Entries = append(files.Entries, entry)
	}
	return files, rows.Err()
}

type accountExportQuery struct {
	name string
	sql  string
}

var accountExportQueries = []accountExportQuery{
	{"account", `SELECT id, username, displayname, mail, description, power, primary_clan, namecolor,
		custom_css, vermail, vermc, casom, bits, bucks, last_online, creation_date, views, feed_captchas,
		pronouns, socials, music_id, disable_autoplay, reduced_motion, banner_effect, banner_text_bg,
		banner_text_bg_border, banner_text_bg_color, banner_text_bg_opacity, banner_text_bg_text,
		certified_creator, contributor_badge, hide_inventory, enable_oneko, disable_bgdim
		FROM users WHERE id = ?`},
	{"previous-usernames", "SELECT * FROM oldusernames WHERE uid = ?"},
	{"previous-display-names", "SELECT * FROM olddisplaynames WHERE uid = ?"},
	{"avatar", "SELECT * FROM avatar WHERE id = ?"},
	{"outfits", "SELECT * FROM outfits WHERE user_id = ?"},
	{"profile-banners", "SELECT * FROM profile_banners WHERE user_id = ?"},
	{"friends", "SELECT * FROM friends WHERE uid = ? OR fid = ?"},
	{"message-groups", `SELECT g.id, g.name FROM message_groups g
		JOIN message_group_members p ON p.group_id = g.id WHERE p.user_id = ? ORDER BY g.id`},
	{"group-messages-sent", `SELECT m.id, m.thread_id AS group_id, m.body,
		DATE_FORMAT(m.created_at, '%Y-%m-%dT%H:%i:%s.%fZ') AS created_at
		FROM group_messages m WHERE m.sender_id = ? ORDER BY m.id`},
	{"messages-sent", `SELECT m.id, IF(t.user_low = m.sender_id, t.user_high, t.user_low) AS recipient_id,
		m.body, DATE_FORMAT(m.created_at, '%Y-%m-%dT%H:%i:%s.%fZ') AS created_at
		FROM direct_messages m JOIN message_threads t ON t.id = m.thread_id
		WHERE m.sender_id = ? ORDER BY m.id`},
	{"archived-messages-sent", `SELECT m.id, m.thread_id, m.body,
		DATE_FORMAT(m.created_at, '%Y-%m-%dT%H:%i:%sZ') AS created_at
		FROM archived_messages m WHERE m.sender_id = ? ORDER BY m.id`},
	{"followers", "SELECT * FROM followers WHERE follower_id = ? OR following_id = ?"},
	{"feed", "SELECT * FROM feed WHERE user_id = ?"},
	{"friends-feed", "SELECT * FROM ffeed WHERE userid = ?"},
	{"feed-comments", "SELECT * FROM feed_comments WHERE user_id = ?"},
	{"feed-reactions", "SELECT * FROM freact WHERE uid = ?"},
	{"friends-feed-reactions", "SELECT * FROM ffreact WHERE uid = ?"},
	{"feed-comment-reactions", "SELECT * FROM creact WHERE uid = ?"},
	{"forum-threads", "SELECT * FROM forum_threads WHERE user_id = ?"},
	{"forum-replies", "SELECT * FROM forum_replies WHERE user_id = ?"},
	{"community-images", "SELECT * FROM community_images WHERE owner_id = ?"},
	{"feed-image-attachments", `SELECT a.* FROM feed_images a
		LEFT JOIN feed f ON a.feed_type = 'worldwide' AND a.feed_id = f.id
		LEFT JOIN ffeed ff ON a.feed_type = 'friends' AND a.feed_id = ff.id
		LEFT JOIN community_images i ON i.id = a.image_id
		WHERE (f.user_id = ? OR ff.userid = ?) AND (a.image_id IS NULL OR i.owner_id = ?)`},
	{"forum-image-attachments", `SELECT a.* FROM forum_images a
		JOIN forum_threads t ON t.id = a.thread_id
		LEFT JOIN forum_replies r ON r.id = a.reply_id
		LEFT JOIN community_images i ON i.id = a.image_id
		WHERE ((a.reply_id IS NULL AND t.user_id = ?) OR r.user_id = ?) AND (a.image_id IS NULL OR i.owner_id = ?)`},
	{"owned-clans", "SELECT * FROM clans WHERE owner_id = ?"},
	{"owned-clan-roles", "SELECT r.* FROM clan_roles r JOIN clans c ON c.id = r.clan_id WHERE c.owner_id = ?"},
	{"clan-memberships", "SELECT * FROM clan_members WHERE user_id = ?"},
	{"clan-join-requests", "SELECT * FROM clan_join_requests WHERE user_id = ?"},
	{"clan-announcements", "SELECT * FROM clan_announcements WHERE user_id = ?"},
	{"clan-wall-posts", "SELECT * FROM clan_wall_posts WHERE user_id = ?"},
	{"clan-wall-reactions", "SELECT * FROM clan_wall_reactions WHERE user_id = ?"},
	{"games", "SELECT * FROM games WHERE creatorid = ?"},
	{"game-ratings", "SELECT * FROM game_ratings WHERE user_id = ?"},
	{"game-and-shop-comments", "SELECT * FROM comments WHERE user_id = ?"},
	{"assets", "SELECT id, uid, name, description, type, file_path, approval_state, created_at, reviewed_at FROM assets WHERE uid = ?"},
	{"shops", "SELECT * FROM shop WHERE creator_id = ?"},
	{"shop-items", "SELECT * FROM shopitem WHERE cid = ? AND creator_type = 'user'"},
	{"inventory", "SELECT * FROM inventory WHERE user_id = ?"},
	{"crate", "SELECT * FROM crate WHERE uid = ?"},
	{"limited-items", "SELECT s.* FROM shop_special_copies s JOIN crate c ON c.id = s.crate_id WHERE c.uid = ?"},
	{"moderation", "SELECT id, action_type, reason, status, creation_date, expires_at FROM modhist WHERE uid = ?"},
	{"registrations", "SELECT ip_hash, created_at FROM registration_ips WHERE user_id = ?"},
	{"remembered-sign-ins", "SELECT exp FROM remember_tokens WHERE uid = ?"},
}

func (r *AccountRepository) ExportAccount(ctx context.Context, id int, archive *zip.Writer, writeFiles func(AccountFiles) error) error {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var active bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users u WHERE u.id = ?
		AND NOT EXISTS(SELECT 1 FROM account_closures c WHERE c.user_id = u.id))`, id).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return ErrAccountUnavailable
	}

	for _, entry := range accountExportQueries {
		writer, err := archive.Create(entry.name + ".json")
		if err != nil {
			return err
		}
		args := make([]any, strings.Count(entry.sql, "?"))
		for i := range args {
			args[i] = id
		}
		rows, err := tx.QueryContext(ctx, entry.sql, args...)
		if err != nil {
			return fmt.Errorf("export %s: %w", entry.name, err)
		}
		if err := writeAccountRows(writer, rows); err != nil {
			return fmt.Errorf("export %s: %w", entry.name, err)
		}
	}
	files, err := readAccountFiles(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return writeFiles(files)
}

func writeAccountRows(writer io.Writer, rows *sql.Rows) error {
	defer rows.Close()
	columns, err := rows.ColumnTypes()
	if err != nil {
		return err
	}
	if _, err := io.WriteString(writer, "["); err != nil {
		return err
	}
	encoder := json.NewEncoder(writer)
	values := make([]any, len(columns))
	dest := make([]any, len(values))
	for i := range values {
		dest[i] = &values[i]
	}
	first := true
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		record := make(map[string]any, len(columns))
		for i, column := range columns {
			value := values[i]
			if b, ok := value.([]byte); ok {
				kind := column.DatabaseTypeName()
				if !strings.HasSuffix(kind, "BLOB") && !strings.HasSuffix(kind, "BINARY") {
					value = string(b)
				}
			}
			record[column.Name()] = value
		}
		if !first {
			if _, err := io.WriteString(writer, ","); err != nil {
				return err
			}
		}
		if err := encoder.Encode(record); err != nil {
			return err
		}
		first = false
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = io.WriteString(writer, "]\n")
	return err
}
