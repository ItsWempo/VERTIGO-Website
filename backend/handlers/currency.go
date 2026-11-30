package handlers

import (
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"wempotexia-frontend/backend/repository"
	"wempotexia-frontend/backend/service"
)

const currencyNoticeKey = "currency_notice"

type currencyForm struct {
	Currency, From, To, FromIcon, ToIcon string
	Step, Receive, Max                   int
	Amount                               int64
}

func CurrencyGet(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	if activeUserID(c) == 0 {
		return currencyLogin(c)
	}
	sess := session.FromContext(c)
	notice, _ := sess.Get(currencyNoticeKey).(string)
	if notice != "" {
		sess.Delete(currencyNoticeKey)
	}
	return renderCurrency(c, "", notice, "", 0)
}

func CurrencyPost(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	userID := activeUserID(c)
	if userID == 0 {
		return currencyLogin(c)
	}
	if !csrfValid(c) {
		return renderCurrency(c.Status(fiber.StatusForbidden), "Refresh the page and try again.", "", "", 0)
	}

	from := c.FormValue("from")
	amount, err := strconv.ParseInt(c.FormValue("amount"), 10, 32)
	if err != nil {
		return renderCurrency(c.Status(fiber.StatusBadRequest), "Enter a positive whole amount.", "", from, 0)
	}
	received, err := service.User.ExchangeCurrency(c.Context(), userID, from, amount)
	switch {
	case errors.Is(err, service.ErrCurrencyAmount), errors.Is(err, service.ErrCurrencyDirection),
		errors.Is(err, service.ErrTicketMultiple), errors.Is(err, service.ErrVertexExchangeLimit):
		return renderCurrency(c.Status(fiber.StatusBadRequest), err.Error()+".", "", from, amount)
	case errors.Is(err, repository.ErrInsufficientCurrency):
		message := "You do not have enough Vertices."
		if from == "tickets" {
			message = "You do not have enough Tickets."
		}
		return renderCurrency(c.Status(fiber.StatusConflict), message, "", from, amount)
	case errors.Is(err, repository.ErrCurrencyBalanceLimit):
		return renderCurrency(c.Status(fiber.StatusConflict), "This exchange would exceed your balance limit.", "", from, amount)
	case err != nil:
		return internalErrorPage(c, err)
	}

	spent, bought := fmt.Sprintf("%d Vertices", amount), fmt.Sprintf("%d Tickets", received)
	if from == "tickets" {
		spent, bought = fmt.Sprintf("%d Tickets", amount), fmt.Sprintf("%d Vertices", received)
		if received == 1 {
			bought = "1 Vertex"
		}
	} else if amount == 1 {
		spent = "1 Vertex"
	}
	session.FromContext(c).Set(currencyNoticeKey, "Converted "+spent+" to "+bought+".")
	return c.Redirect().Status(fiber.StatusSeeOther).To("/currency")
}

func currencyLogin(c fiber.Ctx) error {
	const login = "/login?next=%2Fcurrency"
	if c.Get("HX-Request") == "true" {
		c.Set("HX-Redirect", login)
		return c.SendStatus(fiber.StatusNoContent)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(login)
}

func renderCurrency(c fiber.Ctx, exchangeError, notice, from string, amount int64) error {
	forms := []currencyForm{
		{
			Currency: "vertices", From: "Vertices", To: "Tickets", FromIcon: "verticec.png", ToIcon: "ticketc.png",
			Step: 1, Receive: service.TicketsPerVertex, Max: service.MaxVertexExchange,
		},
		{
			Currency: "tickets", From: "Tickets", To: "Vertices", FromIcon: "ticketc.png", ToIcon: "verticec.png",
			Step: service.TicketsPerVertex, Receive: 1, Max: math.MaxInt32,
		},
	}
	for i := range forms {
		if forms[i].Currency == from && amount > 0 {
			forms[i].Amount = amount
		}
	}
	return Render(c, "pages/currency", fiber.Map{
		"Title":          "Currency Exchange - WEMPOTEXIA",
		"Partial":        c.Get("HX-Request") == "true",
		"CurrencyForms":  forms,
		"ExchangeRate":   service.TicketsPerVertex,
		"ExchangeError":  exchangeError,
		"ExchangeNotice": notice,
	})
}
