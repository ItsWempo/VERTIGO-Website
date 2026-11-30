package handlers

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/database"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/service"
)

func redeemLogin(c fiber.Ctx) error {
	const login = "/login?next=%2Fredeem"
	if c.Get("HX-Request") == "true" {
		c.Set("HX-Redirect", login)
		return c.SendStatus(fiber.StatusNoContent)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(login)
}

func RedeemGet(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	if activeUserID(c) == 0 {
		return redeemLogin(c)
	}
	return renderRedeem(c, "", "", nil)
}

func RedeemPost(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	userID := activeUserID(c)
	if userID == 0 {
		return redeemLogin(c)
	}
	if !csrfValid(c) {
		return serveErrorPage(c, fiber.StatusForbidden)
	}
	if database.DB == nil || service.Shop == nil {
		return serveErrorPage(c, fiber.StatusServiceUnavailable)
	}
	code := strings.TrimSpace(c.FormValue("code"))
	reward, err := service.Shop.RedeemPromoCode(c.Context(), userID, code)
	switch {
	case err == nil:
		return renderRedeem(c, "", "", &reward)
	case errors.Is(err, models.ErrPromoCodeNotFound), errors.Is(err, models.ErrPromoCodeRedeemed),
		errors.Is(err, models.ErrPromoItemUnavailable), errors.Is(err, models.ErrPromoItemOwned), errors.Is(err, models.ErrPromoBalanceLimit):
		c.Status(fiber.StatusUnprocessableEntity)
		return renderRedeem(c, code, err.Error(), nil)
	default:
		return internalErrorPage(c, fmt.Errorf("redeem promo code: %w", err))
	}
}

func renderRedeem(c fiber.Ctx, code, message string, reward *models.PromoCode) error {
	return Render(c, "pages/redeem", fiber.Map{
		"Title":   "Redeem - WEMPOTEXIA",
		"Partial": c.Get("HX-Request") == "true",
		"Code":    code,
		"Error":   message,
		"Reward":  reward,
	})
}

type adminPromoForm struct {
	Code, ItemID, Vertices, Tickets string
	Error                           string
}

func AdminPromoCodePost(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	admin, err := getAdminUser(c)
	if err != nil {
		return adminAuthError(c, err)
	}
	if !csrfValid(c) {
		return serveErrorPage(c, fiber.StatusForbidden)
	}
	if database.DB == nil || service.Shop == nil {
		return serveErrorPage(c, fiber.StatusServiceUnavailable)
	}
	form := adminPromoForm{
		Code:     c.FormValue("code"),
		ItemID:   c.FormValue("item_id"),
		Vertices: c.FormValue("vertices"),
		Tickets:  c.FormValue("tickets"),
	}
	itemID, validItem := promoNumber(form.ItemID)
	vertices, validVertices := promoNumber(form.Vertices)
	tickets, validTickets := promoNumber(form.Tickets)
	if !validItem || !validVertices || !validTickets {
		form.Error = "Enter a valid item ID or whole currency amounts."
	} else {
		err = service.Shop.CreatePromoCode(c.Context(), admin.ID, models.PromoCode{
			Code: form.Code, ItemID: itemID, Vertices: vertices, Tickets: tickets,
		})
		switch {
		case err == nil:
			return c.Redirect().Status(fiber.StatusSeeOther).To("/admin?tab=promocodes")
		case errors.Is(err, models.ErrPromoCodeFormat), errors.Is(err, models.ErrPromoCodeTaken),
			errors.Is(err, models.ErrPromoItemUnavailable), errors.Is(err, models.ErrPromoReward):
			form.Error = err.Error()
		default:
			return internalErrorPage(c, fmt.Errorf("create promo code: %w", err))
		}
	}
	c.Status(fiber.StatusUnprocessableEntity)
	return renderAdminIndex(c, &form)
}

func promoNumber(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, true
	}
	number, err := strconv.ParseUint(raw, 10, 31)
	return int(number), err == nil
}
