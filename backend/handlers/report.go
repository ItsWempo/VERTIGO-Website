package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/database"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/repository"
	"wempotexia-frontend/backend/service"
)

type reportReason struct{ Value, Label string }

var reportReasons = []reportReason{
	{"Inappropriate Content", "Inappropriate content"},
	{"Spam", "Spam"},
	{"Scam/Phishing", "Scam or phishing"},
	{"Harassment/Bullying", "Harassment or bullying"},
	{"Off-site Links", "Off-site links"},
	{"Other", "Other"},
}

var reportLabels = map[string]string{
	"user": "profile", "item": "item", "game": "game", "thread": "thread", "reply": "reply",
	"feed": "feed post", "friends-feed": "friends feed post", "feed-comment": "feed comment", "comment": "comment",
	"clan": "clan", "clan-post": "wall post", "clan-announcement": "announcement",
	"message": "message", "group-message": "group message", "archived-message": "archived message",
}

func reportError(c fiber.Ctx, status int, message string) error {
	return c.Status(status).JSON(fiber.Map{"error": message})
}

func ReportPost(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	userID := activeUserID(c)
	if userID == 0 {
		return reportError(c, fiber.StatusUnauthorized, "Log in to send a report.")
	}
	if !csrfValid(c) {
		return reportError(c, fiber.StatusForbidden, "Reload the page and try again.")
	}
	kind := c.FormValue("target_type")
	id, err := strconv.ParseInt(c.FormValue("target_id"), 10, 64)
	if err != nil || id <= 0 || reportLabels[kind] == "" {
		return reportError(c, fiber.StatusBadRequest, "Invalid report target.")
	}
	reason := c.FormValue("reason")
	if !slices.ContainsFunc(reportReasons, func(option reportReason) bool { return option.Value == reason }) {
		return reportError(c, fiber.StatusBadRequest, "Select a reason.")
	}
	details := strings.TrimSpace(strings.ReplaceAll(c.FormValue("details"), "\r\n", "\n"))
	if !utf8.ValidString(details) || utf8.RuneCountInString(details) > 1000 {
		return reportError(c, fiber.StatusBadRequest, "Keep the details to 1,000 characters or fewer.")
	}
	if database.DB == nil {
		return reportError(c, fiber.StatusServiceUnavailable, "Reports are unavailable right now.")
	}
	if err := service.CheckModerationText(c.Context(), details); err != nil {
		return reportError(c, submissionErrorStatus(err, fiber.StatusBadRequest), err.Error())
	}
	err = repository.NewReportRepository(database.DB).Submit(c.Context(), userID, kind, id, reason, details)
	switch {
	case err == nil:
		return c.SendStatus(fiber.StatusNoContent)
	case errors.Is(err, sql.ErrNoRows):
		return reportError(c, fiber.StatusNotFound, "This content is unavailable for reporting.")
	case errors.Is(err, repository.ErrReportCooldown):
		c.Set(fiber.HeaderRetryAfter, "60")
		return reportError(c, fiber.StatusTooManyRequests, "Wait a minute before sending another report.")
	default:
		recordInternalError(c, err)
		return reportError(c, fiber.StatusInternalServerError, "Could not send the report. Try again.")
	}
}

const adminReportPageSize = 25

type adminReport struct {
	repository.Report
	Label      string
	Target     repository.ReportTarget
	Available  bool
	TargetPath string
	CanRemove  bool
	CanScrub   bool
	FeedImages []int64
}

func adminReportStatus(raw string) string {
	switch raw {
	case "reviewed", "dismissed":
		return raw
	default:
		return "pending"
	}
}

func adminReportURL(status string, before int64) string {
	path := "/admin?tab=reports&status=" + status
	if before > 0 {
		path += "&before=" + strconv.FormatInt(before, 10)
	}
	return path
}

func loadAdminReports(c fiber.Ctx, admin *models.User) (fiber.Map, error) {
	status := adminReportStatus(c.Query("status"))
	before, _ := strconv.ParseInt(c.Query("before"), 10, 64)
	before = max(0, before)
	repo := repository.NewReportRepository(database.DB)
	reports, err := repo.List(c.Context(), status, before, adminReportPageSize+1)
	if err != nil {
		return nil, err
	}
	var next int64
	if len(reports) > adminReportPageSize {
		reports = reports[:adminReportPageSize]
		next = reports[len(reports)-1].ID
	}
	items := make([]adminReport, 0, len(reports))
	for _, report := range reports {
		item := adminReport{Report: report, Label: reportLabels[report.TargetType]}
		if item.Label == "" {
			item.Label = report.TargetType
		}
		target, err := repo.GetTarget(c.Context(), report.TargetType, report.TargetID)
		switch {
		case err == nil:
			item.Available = true
			item.Target = target
			item.TargetPath = reportedContentPath(report, target)
			if report.TargetType == "feed" || report.TargetType == "friends-feed" {
				item.FeedImages, err = repo.FeedImageIDs(c.Context(), report.ID)
				if err != nil {
					return nil, err
				}
			}
			_, scrubSupported := repository.ContentScrubKind(report.TargetType)
			if admin.HasPower(models.PowerModerator) && scrubSupported && target.AuthorID > 0 {
				author, err := service.User.GetUserByID(target.AuthorID)
				if err == nil && author != nil {
					item.CanScrub = canModerateTarget(admin, author)
					item.CanRemove = item.CanScrub && status == "pending" && repository.CanRemoveReportedContent(report.TargetType)
				}
			}
		case !errors.Is(err, sql.ErrNoRows):
			return nil, err
		}
		items = append(items, item)
	}
	notice := ""
	switch c.Query("notice") {
	case "updated":
		notice = "Report updated."
	case "unavailable":
		notice = "That action is no longer available."
	}
	return fiber.Map{"Reports": items, "Status": status, "Before": before, "Next": next, "CSRF": getCSRFToken(c), "Notice": notice}, nil
}

func reportedContentPath(report repository.Report, target repository.ReportTarget) string {
	id := report.TargetID
	switch report.TargetType {
	case "user":
		return fmt.Sprintf("/user/%d", id)
	case "item":
		return fmt.Sprintf("/shop/item/%d", id)
	case "game":
		return fmt.Sprintf("/play/%d", id)
	case "thread":
		return fmt.Sprintf("/forum/t/%d", id)
	case "reply":
		path := fmt.Sprintf("/forum/t/%d", target.ParentID)
		if service.Forum != nil {
			if _, position, err := service.Forum.ReplyLocation(int(target.ParentID), int(id)); err == nil {
				path += fmt.Sprintf("?page=%d", position/forumPageSize+1)
			}
		}
		return fmt.Sprintf("%s#reply-%d", path, id)
	case "feed", "friends-feed", "feed-comment":
		if target.Section == "friends" {
			return ""
		}
		path := fmt.Sprintf("/feed/%d?type=%s", target.ParentID, url.QueryEscape(target.Section))
		if report.TargetType == "feed-comment" {
			path += fmt.Sprintf("#feed-comment-%d", id)
		}
		return path
	case "comment":
		return commentPagePath(service.CommentTarget{Kind: target.Section, ID: int(target.ParentID)}) + fmt.Sprintf("#comment-%d", id)
	case "clan", "clan-post", "clan-announcement":
		path := fmt.Sprintf("/clans/%d", target.ParentID)
		switch report.TargetType {
		case "clan-post":
			path += fmt.Sprintf("#clan-post-%d", id)
		case "clan-announcement":
			path += fmt.Sprintf("#clan-announcement-%d", id)
		}
		return path
	}
	return ""
}

func AdminReportImageGet(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("X-Content-Type-Options", "nosniff")
	if _, err := getAdminUser(c); err != nil {
		return adminAPIError(c, err)
	}
	reportID, reportErr := strconv.ParseInt(c.Params("id"), 10, 64)
	imageID, imageErr := strconv.ParseInt(c.Params("image"), 10, 64)
	if reportErr != nil || imageErr != nil || reportID <= 0 || imageID <= 0 {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if database.DB == nil {
		return c.SendStatus(fiber.StatusServiceUnavailable)
	}
	image, err := repository.NewReportRepository(database.DB).FeedImage(c.Context(), reportID, imageID)
	if errors.Is(err, sql.ErrNoRows) {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if err != nil {
		recordInternalError(c, err)
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	c.Set(fiber.HeaderContentType, image.ContentType)
	return c.Send(image.Content)
}

func AdminReportPost(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	admin, err := getAdminUser(c)
	if err != nil {
		return adminAuthError(c, err)
	}
	if !csrfValid(c) {
		return serveErrorPage(c, fiber.StatusForbidden)
	}
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return serveErrorPage(c, fiber.StatusNotFound)
	}
	if database.DB == nil {
		return serveErrorPage(c, fiber.StatusServiceUnavailable)
	}
	status := adminReportStatus(c.FormValue("status"))
	before, _ := strconv.ParseInt(c.FormValue("before"), 10, 64)
	err = repository.NewReportRepository(database.DB).Resolve(c.Context(), id, admin, c.FormValue("action"))
	notice := "updated"
	switch {
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, repository.ErrReportChanged), errors.Is(err, repository.ErrReportAction):
		notice = "unavailable"
	case err != nil:
		return internalErrorPage(c, err)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(adminReportURL(status, before) + "&notice=" + notice)
}
