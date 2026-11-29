package handlers

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"vertexia-frontend/backend/models"
	"vertexia-frontend/backend/service"
)

type tradeSide struct {
	Title, Field string
	Party        models.TradeParty
	Items        []models.TradeItem
	Selected     map[int]bool
	Vertices     int64
	MaxVertices  int64
}

type tradeRow struct {
	models.TradeOffer
	Partner models.TradeParty
}

func tradeViewer(c fiber.Ctx, next string) (int, error) {
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	viewer := activeUserID(c)
	if viewer == 0 {
		login := "/login?next=" + url.QueryEscape(next)
		if c.Get("HX-Request") == "true" {
			c.Set("HX-Redirect", login)
			return 0, c.SendStatus(fiber.StatusNoContent)
		}
		return 0, c.Redirect().Status(fiber.StatusSeeOther).To(login)
	}
	if service.Trades == nil {
		return 0, serveErrorPage(c, fiber.StatusServiceUnavailable)
	}
	return viewer, nil
}

func tradeTab(tab string) string {
	switch tab {
	case "outbound", "completed", "inactive":
		return tab
	case "history":
		return "completed"
	default:
		return "inbound"
	}
}

func TradesGet(c fiber.Ctx) error {
	tab := tradeTab(c.Query("tab"))
	path := "/trades?tab=" + tab
	viewer, err := tradeViewer(c, path)
	if viewer == 0 {
		return err
	}
	const pageSize = 24
	page, _ := strconv.ParseInt(c.Query("page"), 10, 32)
	page = max(1, page)
	offers, err := service.Trades.List(c.Context(), viewer, tab, pageSize+1, int(page-1)*pageSize)
	if err != nil {
		return internalErrorPage(c, err)
	}
	var rows []tradeRow
	for _, offer := range offers[:min(len(offers), pageSize)] {
		partner := offer.Receiver
		if offer.Receiver.ID == viewer {
			partner = offer.Sender
		}
		rows = append(rows, tradeRow{TradeOffer: offer, Partner: partner})
	}
	data := fiber.Map{
		"Title": "Trades - VERTEXIA", "Tab": tab, "Offers": rows,
		"BulkAction": tab == "inbound" || tab == "outbound",
	}
	if page > 1 {
		data["PrevPage"] = fmt.Sprintf("%s&page=%d", path, page-1)
	}
	if len(offers) > pageSize {
		data["NextPage"] = fmt.Sprintf("%s&page=%d", path, page+1)
	}
	return Render(c, "pages/trades", data)
}

func TradeGet(c fiber.Ctx) error {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return serveErrorPage(c, fiber.StatusNotFound)
	}
	return renderTrade(c, id, "")
}

func renderTrade(c fiber.Ctx, id int64, offerError string) error {
	viewer, err := tradeViewer(c, tradePath(id))
	if viewer == 0 {
		return err
	}
	t, err := service.Trades.Offer(c.Context(), viewer, id, false)
	if err != nil {
		return tradeLookupError(c, err)
	}
	give := tradeSide{Party: t.Sender, Items: t.SenderItems, Vertices: t.Sender.Vertices}
	receive := tradeSide{Party: t.Receiver, Items: t.ReceiverItems, Vertices: t.Receiver.Vertices}
	incoming := t.Receiver.ID == viewer
	if incoming {
		give, receive = receive, give
	}
	give.Title, receive.Title = "You give", "You receive"
	back := "inbound"
	switch {
	case t.State == "completed":
		back = "completed"
	case t.State != "pending":
		back = "inactive"
	case !incoming:
		back = "outbound"
	}
	return Render(c, "pages/trade", fiber.Map{
		"Title": "Trade Offer - VERTEXIA", "Offer": t, "Sides": []tradeSide{give, receive},
		"Partner": receive.Party, "BackTab": back, "Incoming": incoming, "TradeError": offerError,
		"CanAccept": incoming && t.State == "pending" && service.Trades.CanTrade(c.Context(), viewer, receive.Party.ID),
	})
}

func TradeNew(c fiber.Ctx) error {
	peer, err := strconv.ParseInt(c.Params("user"), 10, 32)
	if err != nil || peer <= 0 {
		return serveErrorPage(c, fiber.StatusNotFound)
	}
	viewer, err := tradeViewer(c, fmt.Sprintf("/trades/new/%d", peer))
	if viewer == 0 {
		return err
	}
	return renderTradeComposer(c, viewer, int(peer), 0, rand.Text(), models.TradeTerms{}, "")
}

func TradeCounter(c fiber.Ctx) error {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return serveErrorPage(c, fiber.StatusNotFound)
	}
	viewer, err := tradeViewer(c, tradePath(id)+"/counter")
	if viewer == 0 {
		return err
	}
	original, err := service.Trades.Offer(c.Context(), viewer, id, false)
	if err != nil {
		return tradeLookupError(c, err)
	}
	if original.Receiver.ID != viewer || original.State != "pending" {
		return c.Redirect().To(tradePath(id))
	}
	terms := models.TradeTerms{GiveVertices: original.Receiver.Vertices, ReceiveVertices: original.Sender.Vertices}
	for _, item := range original.ReceiverItems {
		terms.Give = append(terms.Give, item.CrateID)
	}
	for _, item := range original.SenderItems {
		terms.Receive = append(terms.Receive, item.CrateID)
	}
	return renderTradeComposer(c, viewer, original.Sender.ID, id, rand.Text(), terms, "")
}

func renderTradeComposer(c fiber.Ctx, viewer, other int, counterOf int64, key string, terms models.TradeTerms, offerError string) error {
	if viewer == other {
		return serveErrorPage(c, fiber.StatusNotFound)
	}
	you, peer, yours, theirs, err := service.Trades.Inventory(c.Context(), viewer, other)
	blocked := errors.Is(err, models.ErrTradePrivate) || errors.Is(err, models.ErrTradeUnavailable)
	if blocked {
		offerError = err.Error()
	} else if err != nil {
		return tradeLookupError(c, err)
	}
	give := tradeSide{"You give", "give", you, yours, tradeSelection(terms.Give), terms.GiveVertices, max(0, you.Vertices)}
	receive := tradeSide{"You receive", "receive", peer, theirs, tradeSelection(terms.Receive), terms.ReceiveVertices, math.MaxInt32}
	return Render(c, "pages/trade_new", fiber.Map{
		"Title": "Trade Offer - VERTEXIA", "Partner": peer, "Sides": []tradeSide{give, receive},
		"CounterOf": counterOf, "TradeKey": key, "Slots": models.TradeSlots, "TradeError": offerError, "Blocked": blocked,
	})
}

func tradeSelection(ids []int) map[int]bool {
	selected := make(map[int]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	return selected
}

func readTradeSide(c fiber.Ctx, field string) ([]int, int64, error) {
	raw := c.Request().PostArgs().PeekMulti(field)
	if len(raw) > models.TradeSlots {
		return nil, 0, models.ErrTradeTerms
	}
	ids := make([]int, 0, len(raw))
	for _, value := range raw {
		id, err := strconv.ParseInt(string(value), 10, 32)
		if err != nil || id <= 0 {
			return nil, 0, models.ErrTradeTerms
		}
		ids = append(ids, int(id))
	}
	amount := strings.TrimSpace(c.FormValue(field + "_vertices"))
	if amount == "" {
		return ids, 0, nil
	}
	vertices, err := strconv.ParseInt(amount, 10, 32)
	if err != nil || vertices < 0 {
		return ids, 0, models.ErrTradeTerms
	}
	return ids, vertices, nil
}

func TradeCreate(c fiber.Ctx) error {
	peer, err := strconv.ParseInt(c.Params("user"), 10, 32)
	if err != nil || peer <= 0 {
		return serveErrorPage(c, fiber.StatusNotFound)
	}
	viewer, err := tradeViewer(c, fmt.Sprintf("/trades/new/%d", peer))
	if viewer == 0 {
		return err
	}
	if !csrfValid(c) {
		return serveErrorPage(c, fiber.StatusForbidden)
	}
	counterOf, err := strconv.ParseInt(c.FormValue("counter_of", "0"), 10, 64)
	key := c.FormValue("request_key")
	if err != nil || counterOf < 0 || !validTradeKey(key) {
		return c.Status(fiber.StatusBadRequest).SendString("Open the offer form and try again.")
	}
	give, giveVertices, giveErr := readTradeSide(c, "give")
	receive, receiveVertices, receiveErr := readTradeSide(c, "receive")
	terms := models.TradeTerms{Give: give, Receive: receive, GiveVertices: giveVertices, ReceiveVertices: receiveVertices}
	if giveErr != nil || receiveErr != nil {
		return renderTradeComposer(c.Status(fiber.StatusBadRequest), viewer, int(peer), counterOf, key, terms, models.ErrTradeTerms.Error())
	}
	id, created, err := service.Trades.Create(c.Context(), viewer, int(peer), terms, counterOf, key)
	if err == nil {
		if created {
			publishNotification("trade_offer", viewer, tradePath(id), int(peer))
			notifyMessageUsers(viewer, int(peer))
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To(tradePath(id))
	}
	if errors.Is(err, models.ErrTradeClosed) && counterOf != 0 {
		return renderTrade(c.Status(fiber.StatusConflict), counterOf, err.Error())
	}
	if tradeOfferError(err) {
		return renderTradeComposer(c.Status(fiber.StatusConflict), viewer, int(peer), counterOf, key, terms, err.Error())
	}
	return tradeLookupError(c, err)
}

func validTradeKey(key string) bool {
	return len(key) == 26 && strings.IndexFunc(key, func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < '2' || r > '7')
	}) < 0
}

func TradeRespond(c fiber.Ctx) error {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return serveErrorPage(c, fiber.StatusNotFound)
	}
	viewer, err := tradeViewer(c, tradePath(id))
	if viewer == 0 {
		return err
	}
	if !csrfValid(c) {
		return serveErrorPage(c, fiber.StatusForbidden)
	}
	users, err := service.Trades.Respond(c.Context(), id, viewer, c.FormValue("action"))
	if tradeOfferError(err) {
		return renderTrade(c.Status(fiber.StatusConflict), id, err.Error())
	}
	if err != nil {
		return tradeLookupError(c, err)
	}
	for _, user := range users {
		refreshAvatarRendersAsync(user)
	}
	if c.FormValue("action") == "accept" {
		if offer, err := service.Trades.Offer(c.Context(), viewer, id, false); err == nil {
			publishNotification("trade_complete", viewer, tradePath(id), offer.Sender.ID)
			notifyMessageUsers(viewer, offer.Sender.ID)
		}
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(tradePath(id))
}

func TradeCloseAll(c fiber.Ctx) error {
	viewer, err := tradeViewer(c, "/trades")
	if viewer == 0 {
		return err
	}
	if !csrfValid(c) {
		return serveErrorPage(c, fiber.StatusForbidden)
	}
	tab := c.FormValue("tab")
	if tab != "inbound" && tab != "outbound" {
		return serveErrorPage(c, fiber.StatusBadRequest)
	}
	if err := service.Trades.CloseAll(c.Context(), viewer, tab); err != nil {
		return internalErrorPage(c, err)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/trades?tab=" + tab)
}

func TradePreferencePost(c fiber.Ctx) error {
	viewer, err := tradeViewer(c, "/settings?tab=privacy")
	if viewer == 0 {
		return err
	}
	if !csrfValid(c) {
		return serveErrorPage(c, fiber.StatusForbidden)
	}
	if err := service.Trades.SetPreference(c.Context(), viewer, c.FormValue("trades_enabled") == "1"); err != nil {
		return internalErrorPage(c, err)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/settings?tab=privacy&trade_saved=1")
}

func LegacyTradeGet(c fiber.Ctx) error {
	id, err := strconv.ParseInt(c.Query("id"), 10, 32)
	if err != nil || id <= 0 {
		return serveErrorPage(c, fiber.StatusNotFound)
	}
	viewer, err := tradeViewer(c, fmt.Sprintf("/trades/view.php?id=%d", id))
	if viewer == 0 {
		return err
	}
	offer, err := service.Trades.Offer(c.Context(), viewer, id, true)
	if err != nil {
		return tradeLookupError(c, err)
	}
	return c.Redirect().To(tradePath(offer.ID))
}

func LegacyTradeSend(c fiber.Ctx) error {
	target, err := strconv.ParseInt(c.Query("user", c.Query("id")), 10, 32)
	if err != nil || target <= 0 {
		return c.Redirect().To("/trades")
	}
	return c.Redirect().To(fmt.Sprintf("/trades/new/%d", target))
}

func tradePath(id int64) string {
	return "/trades/" + strconv.FormatInt(id, 10)
}

func tradeLookupError(c fiber.Ctx, err error) error {
	if errors.Is(err, models.ErrTradeNotFound) {
		return serveErrorPage(c, fiber.StatusNotFound)
	}
	return internalErrorPage(c, err)
}

func tradeOfferError(err error) bool {
	return errors.Is(err, models.ErrTradePrivate) || errors.Is(err, models.ErrTradeTerms) ||
		errors.Is(err, models.ErrTradeEmpty) || errors.Is(err, models.ErrTradeCopy) ||
		errors.Is(err, models.ErrTradeDuplicate) || errors.Is(err, models.ErrTradeFunds) ||
		errors.Is(err, models.ErrTradeBalance) || errors.Is(err, models.ErrTradeClosed) ||
		errors.Is(err, models.ErrTradeUnavailable)
}
