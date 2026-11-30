package handlers

import (
	"context"
	"errors"
	"html/template"
	"log"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"wempotexia-frontend/backend/config"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/service"
)

var assetVersion = strconv.FormatInt(time.Now().Unix(), 10)

func AssetVersion() string {
	return assetVersion
}

const activeUserLocal = "activeUser"

type activeUser struct {
	sessionUserID   any
	sessionUsername any
	id              int
	username        string
	ban             *models.AccountBan
}

func (a activeUser) belongsTo(sess *session.Middleware) bool {
	return a.sessionUserID == sess.Get("user_id") && a.sessionUsername == sess.Get("username")
}

func GetActiveUser(c fiber.Ctx) string {
	return currentActiveUser(c).username
}

func currentActiveUser(c fiber.Ctx) activeUser {
	sess := session.FromContext(c)
	if sess == nil {
		return activeUser{}
	}
	if cached, ok := c.Locals(activeUserLocal).(activeUser); ok && cached.belongsTo(sess) {
		return cached
	}
	user := resolveActiveUser(c, sess)
	user.sessionUserID = sess.Get("user_id")
	user.sessionUsername = sess.Get("username")
	c.Locals(activeUserLocal, user)
	return user
}

func resolveActiveUser(c fiber.Ctx, sess *session.Middleware) activeUser {
	usernameVal := sess.Get("username")
	if usernameStr, ok := usernameVal.(string); ok && usernameStr != "" {
		if service.User == nil {
			return activeUser{username: usernameStr}
		}
		if userID, ok := sess.Get("user_id").(int); ok {
			u, err := service.User.GetUserByID(userID)
			if err == nil && u != nil {
				ban, err := service.CheckAccountAccess(u.ID)
				if ban != nil {
					return activeUser{ban: ban}
				}
				if err == nil {
					if time.Since(u.LastOnline) >= time.Minute {
						_ = service.User.UpdateLastOnline(u.ID)
					}
					return activeUser{id: u.ID, username: u.Username}
				}
			}
		}
	}

	cookieVal := c.Cookies("wempotexia_remember")
	if cookieVal == "" || service.Auth == nil {
		return activeUser{}
	}

	user, ban, err := service.Auth.ValidateRememberToken(cookieVal)
	if err != nil || user == nil {
		return activeUser{}
	}

	setAuthenticatedSession(sess, user.ID, user.Username)
	if ban != nil {
		return activeUser{ban: ban}
	}
	return activeUser{id: user.ID, username: user.Username}
}

func setAuthenticatedSession(sess *session.Middleware, userID int, username string) {
	sess.Set("user_id", userID)
	sess.Set("username", username)
}

func activeUserID(c fiber.Ctx) int {
	return currentActiveUser(c).id
}

func navbarCounts(ctx context.Context, userID int) (unread, pending int, err error) {
	var messageErr, friendErr error
	if service.Messages != nil {
		unread, messageErr = service.Messages.UnreadCount(ctx, userID)
	}
	if service.Friend != nil {
		pending, friendErr = service.Friend.GetPendingRequestCount(ctx, userID)
	}
	return unread, pending, errors.Join(messageErr, friendErr)
}

func NavbarCountsGet(c fiber.Ctx) error {
	c.Set("Cache-Control", "private, no-store")
	user := activeUserID(c)
	if user == 0 {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	unread, pending, err := navbarCounts(c.Context(), user)
	if err != nil {
		return err
	}
	rewardPending, err := service.User.DailyRewardNoticePending(c.Context(), user)
	if err != nil {
		log.Printf("Check daily reward for user %d: %v", user, err)
	}
	pendingTrades := pendingTradeCount(c.Context(), user)
	return c.JSON(fiber.Map{
		"userId": user, "unreadMessages": unread, "pendingFriendRequests": pending,
		"pendingTrades":      pendingTrades,
		"dailyRewardPending": rewardPending,
	})
}

func pendingTradeCount(ctx context.Context, userID int) int {
	if service.Trades == nil || userID <= 0 {
		return 0
	}
	count, _ := service.Trades.InboundCount(ctx, userID)
	return count
}

func DailyRewardNoticePost(c fiber.Ctx) error {
	c.Set("Cache-Control", "private, no-store")
	user := activeUserID(c)
	if user == 0 {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	if !csrfValid(c) {
		return c.SendStatus(fiber.StatusForbidden)
	}
	bits, bucks, claimed, err := service.User.ClaimDailyRewardNotice(c.Context(), user)
	if err != nil {
		return err
	}
	if !claimed {
		return c.SendStatus(fiber.StatusNoContent)
	}
	return c.JSON(fiber.Map{
		"userId": user, "bits": bits, "bucks": bucks,
		"tickets": service.DailyRewardTickets, "vertices": service.DailyRewardVertices,
	})
}

func Render(c fiber.Ctx, view string, data fiber.Map, layouts ...string) error {
	layout := "layouts/main"
	if c.Get("HX-Request") == "true" {
		layout = "layouts/htmx"
	}
	if len(layouts) > 0 {
		layout = layouts[0]
	}

	username := GetActiveUser(c)
	data["AssetV"] = assetVersion
	data["RateLimitsDisabled"] = config.RateLimitsDisabled()
	data["CanScrubContent"] = false
	if username != "" {
		data["Username"] = username
		data["IsLoggedIn"] = true

		bucks := 0
		bits := 0
		userID := 0
		pendingFriends := 0
		unreadMessages := 0
		isAdmin := false
		disableAutoplay := false
		reducedMotion := false
		disableBgdim := false
		enableOneko := false
		customCSS := template.CSS("")
		if service.User != nil {
			u, err := service.User.GetUserByUsername(username)
			if err == nil && u != nil {
				bucks = u.Bucks
				bits = u.Bits
				userID = u.ID
				isAdmin = u.HasAdminAccess()
				data["CanScrubContent"] = u.HasPower(models.PowerModerator)
				disableAutoplay = u.DisableAutoplay
				reducedMotion = u.ReducedMotion
				disableBgdim = u.DisableBgdim
				enableOneko = u.EnableOneko
				if u.CustomCSS.Valid {
					customCSS = template.CSS(u.CustomCSS.String)
				}
				unreadMessages, pendingFriends, _ = navbarCounts(c.Context(), u.ID)
			}
		}
		data["Bucks"] = bucks
		data["Bits"] = bits
		data["UserID"] = userID
		data["IsAdmin"] = isAdmin
		data["PendingFriendRequestsCount"] = pendingFriends
		data["UnreadMessageCount"] = unreadMessages
		data["PendingTradeCount"] = pendingTradeCount(c.Context(), userID)
		data["ViewerDisableAutoplay"] = disableAutoplay
		data["ViewerReducedMotion"] = reducedMotion
		data["ViewerDisableBgdim"] = disableBgdim
		data["ViewerEnableOneko"] = enableOneko
		data["ViewerCustomCSS"] = customCSS
		data["CSRF"] = getCSRFToken(c)
		data["ReportReasons"] = reportReasons
		data["ViewerClan"] = nil
		if service.Clan != nil && userID > 0 {
			if worn, err := service.Clan.WornClan(userID); err == nil && worn != nil && worn.HasTag() {
				data["ViewerClan"] = worn
			}
		}
	} else {
		data["Username"] = ""
		data["IsLoggedIn"] = false
		data["Bucks"] = 0
		data["Bits"] = 0
		data["UserID"] = 0
		data["IsAdmin"] = false
		data["PendingFriendRequestsCount"] = 0
		data["ViewerDisableAutoplay"] = false
		data["ViewerReducedMotion"] = false
		data["ViewerDisableBgdim"] = false
		data["ViewerEnableOneko"] = false
		data["ViewerCustomCSS"] = template.CSS("")
		data["ViewerClan"] = nil
	}

	return c.Render(view, data, layout)
}
