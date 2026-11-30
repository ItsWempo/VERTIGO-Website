package handlers

import (
	"database/sql"
	"errors"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/database"
	"wempotexia-frontend/backend/models"
)

var gameMediaPathPattern = regexp.MustCompile(`^(?:[1-9][0-9]*|thumbs/[1-9][0-9]*(?:_[1-9][0-9]*)?)\.png$`)

func ModeratedMedia(c fiber.Ctx) error {
	if c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead {
		return c.Next()
	}
	decoded, err := url.PathUnescape(c.Path())
	if err != nil {
		return fiber.ErrNotFound
	}
	mediaPath := path.Clean(strings.ReplaceAll(decoded, "\\", "/"))
	canonical := strings.ToLower(mediaPath)
	for _, prefix := range []string{"/static/renders/shop/", "/static/renders/outfits/", "/static/renders/avatars/", "/static/renders/meshes/"} {
		if strings.HasPrefix(canonical, prefix) {
			c.Set(fiber.HeaderCacheControl, "no-store")
			return fiber.ErrNotFound
		}
	}
	for _, prefix := range []string{"/assets/uploads/shop/", "/assets/shop/", "/static/uploads/shop/"} {
		if relative, ok := strings.CutPrefix(canonical, prefix); ok {
			category, filename, ok := strings.Cut(relative, "/")
			ext := path.Ext(filename)
			id, err := strconv.Atoi(strings.TrimSuffix(filename, ext))
			if !ok || err != nil || id <= 0 || (ext != ".png" && ext != ".obj") {
				return fiber.ErrNotFound
			}
			media, err := shopMediaForRequest(c, id, true)
			if err != nil {
				return err
			}
			filePath := strings.TrimPrefix(mediaPath, "/")
			if media.revision != "" {
				if !media.matches(category, ext) {
					return fiber.ErrNotFound
				}
				filePath = models.ShopMediaRevisionPath(id, media.revision, ext)
				c.Request().Header.Del(fiber.HeaderIfModifiedSince)
			}
			c.Set("X-Content-Type-Options", "nosniff")
			return c.SendFile(filePath, fiber.SendFile{CacheDuration: -1})
		}
	}
	switch {
	case strings.HasPrefix(canonical, "/static/uploads/games/"):
		if !gameMediaPathPattern.MatchString(strings.TrimPrefix(canonical, "/static/uploads/games/")) {
			err = fiber.ErrNotFound
		}
	case strings.HasPrefix(canonical, "/static/uploads/banners/"):
		err = allowProfileBanner(c, strings.TrimPrefix(canonical, "/static/uploads/banners/"))
	case strings.HasPrefix(canonical, "/static/uploads/clans/"):
		err = allowClanMedia(c, mediaPath)
	default:
		return c.Next()
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	if err != nil {
		return err
	}
	c.Set("X-Content-Type-Options", "nosniff")
	return c.SendFile(strings.TrimPrefix(mediaPath, "/"), fiber.SendFile{CacheDuration: -1})
}

type shopMedia struct {
	category, revision string
}

func (m shopMedia) matches(category, ext string) bool {
	requested, _ := models.NormalizeShopCategory(category)
	return requested != "all" && requested == m.category && (ext != ".obj" || models.IsShopModel(requested))
}

func shopMediaOwner(item *models.ShopItem) int {
	if item.CreatorType == "user" {
		return item.CID
	}
	return 0
}

func shopMediaForRequest(c fiber.Ctx, id int, preview bool) (shopMedia, error) {
	c.Set(fiber.HeaderCacheControl, "no-store")
	if database.DB == nil {
		return shopMedia{}, fiber.ErrServiceUnavailable
	}
	var media shopMedia
	var item models.ShopItem
	err := database.DB.QueryRowContext(c.Context(), `SELECT type, media_revision, approval_state, deleted, cid, creator_type
	FROM shopitem WHERE id = ?`, id).Scan(&media.category, &media.revision, &item.ApprovalState, &item.Deleted, &item.CID, &item.CreatorType)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		recordInternalError(c, err)
		return shopMedia{}, fiber.ErrInternalServerError
	}
	if err == nil && (item.Deleted != 0 || (item.ApprovalState != models.ShopApprovalApproved &&
		!(preview && item.IsPending() && canPreviewUnapprovedMedia(c, shopMediaOwner(&item))))) {
		return shopMedia{}, fiber.ErrNotFound
	}
	if args := c.Request().URI().QueryArgs(); args.Has("revision") && c.Query("revision") != media.revision {
		return shopMedia{}, fiber.ErrConflict
	}
	media.category, _ = models.NormalizeShopCategory(media.category)
	return media, nil
}

func allowProfileBanner(c fiber.Ctx, filename string) error {
	stem, ok := strings.CutSuffix(filename, ".png")
	id, err := strconv.Atoi(stem)
	if !ok || err != nil || id <= 0 || strconv.Itoa(id) != stem || database.DB == nil {
		return fiber.ErrNotFound
	}
	var ownerID int
	var status string
	err = database.DB.QueryRowContext(c.Context(), "SELECT user_id, status FROM profile_banners WHERE id = ? AND banner_type = 'image'", id).
		Scan(&ownerID, &status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fiber.ErrNotFound
	case err != nil:
		recordInternalError(c, err)
		return fiber.ErrInternalServerError
	case status == models.BannerStatusApproved, status == models.BannerStatusPending && canPreviewUnapprovedMedia(c, ownerID):
		return nil
	default:
		return fiber.ErrNotFound
	}
}

func allowClanMedia(c fiber.Ctx, mediaPath string) error {
	name := path.Base(mediaPath)
	stem, png := strings.CutSuffix(name, ".png")
	rawID, _, _ := strings.Cut(stem, "_")
	id, err := strconv.Atoi(rawID)
	if !png || err != nil || id <= 0 || database.DB == nil {
		return fiber.ErrNotFound
	}
	var ownerID int
	var live, pending bool
	err = database.DB.QueryRowContext(c.Context(), `SELECT owner_id,
					  ? IN (SUBSTRING_INDEX(icon, '?', 1), SUBSTRING_INDEX(banner, '?', 1)),
					  ? IN (SUBSTRING_INDEX(icon_pending, '?', 1), SUBSTRING_INDEX(banner_pending, '?', 1))
	FROM clans WHERE id = ?`, mediaPath, mediaPath, id).Scan(&ownerID, &live, &pending)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fiber.ErrNotFound
	case err != nil:
		recordInternalError(c, err)
		return fiber.ErrInternalServerError
	case live, pending && canPreviewUnapprovedMedia(c, ownerID):
		return nil
	default:
		return fiber.ErrNotFound
	}
}

func canPreviewUnapprovedMedia(c fiber.Ctx, ownerID int) bool {
	if ownerID > 0 && activeUserID(c) == ownerID {
		return true
	}
	_, err := getAdminUser(c)
	return err == nil
}
