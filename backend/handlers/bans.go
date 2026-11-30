package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/repository"
	"wempotexia-frontend/backend/service"
)

func EnforceAccountBan(c fiber.Ctx) error {
	path := strings.TrimRight(strings.ToLower(c.Path()), "/")
	if path == "/banned" || path == "/logout" || path == "/tos" || path == "/privacy" || strings.HasPrefix(path, "/static/") {
		return c.Next()
	}
	if currentActiveUser(c).ban == nil {
		return c.Next()
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	if c.Get("HX-Request") == "true" {
		return redirectToBan(c)
	}
	if strings.HasPrefix(path, "/api/") || path == "/auth/validate" || strings.Contains(c.Get(fiber.HeaderAccept), fiber.MIMEApplicationJSON) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "Account banned"})
	}
	if strings.HasPrefix(path, "/ws/") {
		return c.SendStatus(fiber.StatusForbidden)
	}
	return redirectToBan(c)
}

func redirectToBan(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	if c.Get("HX-Request") == "true" {
		c.Set("HX-Redirect", "/banned")
		return c.SendStatus(fiber.StatusForbidden)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/banned")
}

func BannedGet(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	ban := currentActiveUser(c).ban
	if ban == nil {
		return c.Redirect().To("/")
	}
	return Render(c.Status(fiber.StatusForbidden), "pages/banned", fiber.Map{
		"Title": "Account Banned - WEMPOTEXIA",
		"Ban":   ban,
	}, "layouts/main")
}

type adminBanForm struct {
	Reason string
	Hours  string
	Error  string
}

func AdminBanUserPost(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	admin, target, err := adminTargetForAction(c)
	if err != nil || admin == nil || target == nil {
		return err
	}
	if !canModerateTarget(admin, target) {
		return serveErrorPage(c, fiber.StatusForbidden)
	}
	if service.ModHistory == nil {
		return fiber.ErrServiceUnavailable
	}

	form := &adminBanForm{Reason: c.FormValue("reason"), Hours: c.FormValue("hours")}
	hours, parseErr := strconv.Atoi(strings.TrimSpace(form.Hours))
	if parseErr != nil {
		hours = 0
	}
	err = service.ModHistory.Ban(c.Context(), admin.ID, target.ID, form.Reason, hours)
	switch {
	case errors.Is(err, repository.ErrBanForbidden):
		return serveErrorPage(c, fiber.StatusForbidden)
	case errors.Is(err, sql.ErrNoRows):
		return serveErrorPage(c, fiber.StatusNotFound)
	case errors.Is(err, repository.ErrAlreadyBanned):
		form.Error = err.Error()
		return renderAdminUser(c.Status(fiber.StatusConflict), form)
	case errors.Is(err, service.ErrInvalidBanReason), errors.Is(err, service.ErrInvalidBanHours),
		errors.Is(err, service.ErrTextBlocked), errors.Is(err, service.ErrTextCheckUnavailable):
		form.Error = err.Error()
		return renderAdminUser(c.Status(submissionErrorStatus(err, fiber.StatusBadRequest)), form)
	case err != nil:
		return internalErrorPage(c, err)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(fmt.Sprintf("/admin/users/%d", target.ID))
}
