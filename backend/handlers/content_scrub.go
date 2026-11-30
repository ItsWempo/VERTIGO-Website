package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/database"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/repository"
)

func adminContentScrub(c fiber.Ctx) (*models.User, error) {
	c.Set(fiber.HeaderCacheControl, "no-store")
	admin, err := getAdminUser(c)
	if err != nil {
		return nil, err
	}
	if !admin.HasPower(models.PowerModerator) {
		return nil, fiber.ErrForbidden
	}
	if database.DB == nil {
		return nil, fiber.ErrServiceUnavailable
	}
	return admin, nil
}

func AdminContentScrubPage(c fiber.Ctx) error {
	admin, err := adminContentScrub(c)
	if err != nil {
		return err
	}
	if c.Params("kind") != "" {
		return renderContentScrub(c, admin, c.Params("kind"), c.Params("id"), "")
	}
	return renderContentScrub(c, admin, c.Query("kind"), c.Query("id"), "")
}

func renderContentScrub(c fiber.Ctx, admin *models.User, key, rawID, notice string) error {
	data := fiber.Map{"Title": "Scrub Content - WEMPOTEXIA", "Kinds": repository.ScrubKinds, "Kind": key, "LookupID": rawID, "Notice": notice}
	if c.Query("updated") == "1" {
		data["Notice"] = "Content scrubbed."
	}
	if key == "" && rawID == "" {
		return Render(c, "pages/admin_content", data)
	}
	kind, ok := repository.ContentScrubKind(key)
	id, err := strconv.ParseInt(rawID, 10, 64)
	if !ok || err != nil || id <= 0 {
		data["Notice"] = "Select a content type and enter a valid ID."
		return Render(c.Status(fiber.StatusBadRequest), "pages/admin_content", data)
	}
	repo := repository.NewReportRepository(database.DB)
	target, err := repo.ContentScrubTarget(c.Context(), admin, kind.Key, id)
	switch {
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, repository.ErrScrubForbidden):
		if c.Query("updated") != "1" {
			data["Notice"] = "Content unavailable for scrubbing."
			c.Status(fiber.StatusNotFound)
		}
	case err != nil:
		recordInternalError(c, err)
		return fiber.ErrInternalServerError
	default:
		data["Target"] = target
		data["TargetID"] = id
		data["TargetLabel"] = kind.Label
		fields := kind.Fields
		if target.Legacy {
			fields = slices.DeleteFunc(slices.Clone(fields), func(field repository.ScrubField) bool { return field.Key == "files" })
		}
		data["Fields"] = fields
		data["TargetPath"] = reportedContentPath(repository.Report{TargetType: kind.Key, TargetID: id}, target.ReportTarget)
		if kind.Key == "asset" {
			data["TargetPath"] = fmt.Sprintf("/assets/%d/file", id)
		}
		if kind.Key == "image" {
			data["TargetPath"] = fmt.Sprintf("/admin/content/image/%d/preview", id)
		}
		data["ImageIDs"], err = repo.ContentScrubImageIDs(c.Context(), kind.Key, id)
		if err != nil {
			recordInternalError(c, err)
			return fiber.ErrInternalServerError
		}
	}
	return Render(c, "pages/admin_content", data)
}

func AdminContentScrubImageGet(c fiber.Ctx) error {
	admin, err := adminContentScrub(c)
	if err != nil {
		return err
	}
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return fiber.ErrNotFound
	}
	image, err := repository.NewReportRepository(database.DB).ContentScrubImage(c.Context(), admin, id)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, repository.ErrScrubForbidden) {
		return fiber.ErrNotFound
	}
	if err != nil {
		recordInternalError(c, err)
		return fiber.ErrInternalServerError
	}
	c.Set(fiber.HeaderContentType, image.ContentType)
	c.Set("X-Content-Type-Options", "nosniff")
	return c.Send(image.Content)
}

func AdminContentScrubPost(c fiber.Ctx) error {
	admin, err := adminContentScrub(c)
	if err != nil {
		return err
	}
	if !csrfValid(c) {
		return fiber.ErrForbidden
	}
	key, rawID := c.Params("kind"), c.Params("id")
	_, ok := repository.ContentScrubKind(key)
	id, err := strconv.ParseInt(rawID, 10, 64)
	if !ok || err != nil || id <= 0 {
		return fiber.ErrBadRequest
	}
	reason := strings.TrimSpace(c.FormValue("reason"))
	if reason == "" || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > 500 {
		return renderContentScrub(c.Status(fiber.StatusBadRequest), admin, key, rawID, "Enter a reason of 1 to 500 characters.")
	}
	field := c.FormValue("field")
	var stageGameMedia func() error
	var staged []scrubbedGameFile
	if key == "game" && (field == "icon" || field == "thumbnails") && id <= math.MaxInt32 {
		gameMediaMu.Lock()
		defer gameMediaMu.Unlock()
		stageGameMedia = func() error {
			var stageErr error
			staged, stageErr = stageScrubbedGameMedia(int(id), field)
			return stageErr
		}
	}
	repo := repository.NewReportRepository(database.DB)
	err = repo.ScrubContent(c.Context(), admin.ID, key, id, field, reason, stageGameMedia)
	for _, file := range staged {
		if err != nil {
			if restoreErr := os.Rename(file.staged, file.original); restoreErr != nil {
				recordInternalError(c, restoreErr)
				continue
			}
		} else if removeErr := os.Remove(file.staged); removeErr != nil {
			recordInternalError(c, removeErr)
			continue
		}
		_ = os.Remove(filepath.Dir(file.staged))
	}
	switch {
	case err == nil:
		return c.Redirect().Status(fiber.StatusSeeOther).To(fmt.Sprintf("/admin/content/%s/%d?updated=1", key, id))
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, repository.ErrScrubForbidden):
		return fiber.ErrNotFound
	case errors.Is(err, repository.ErrScrubField):
		return renderContentScrub(c.Status(fiber.StatusBadRequest), admin, key, rawID, "Select a field to scrub.")
	case errors.Is(err, repository.ErrScrubUnchanged):
		return renderContentScrub(c.Status(fiber.StatusConflict), admin, key, rawID, "There is nothing left to scrub in that field.")
	default:
		recordInternalError(c, err)
		return fiber.ErrInternalServerError
	}
}

type scrubbedGameFile struct {
	original, staged string
}

func stageScrubbedGameMedia(id int, field string) ([]scrubbedGameFile, error) {
	paths := []string{gameIconPath(id)}
	if field == "thumbnails" {
		paths = nil
		for index := 1; index <= gameMaxThumbnails; index++ {
			paths = append(paths, gameThumbPath(id, index))
		}
	}
	var staged []scrubbedGameFile
	for _, original := range paths {
		if info, err := os.Lstat(original); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return staged, err
		} else if !info.Mode().IsRegular() {
			return staged, fmt.Errorf("game media is not a regular file: %s", original)
		}
		dir, err := os.MkdirTemp(filepath.Dir(original), ".scrub-")
		if err != nil {
			return staged, err
		}
		destination := filepath.Join(dir, filepath.Base(original))
		if err := os.Rename(original, destination); err != nil {
			_ = os.Remove(dir)
			return staged, err
		}
		staged = append(staged, scrubbedGameFile{original, destination})
	}
	if len(staged) == 0 {
		return nil, repository.ErrScrubUnchanged
	}
	return staged, nil
}
