package handlers

import (
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/service"
)

func isSafeRedirect(ref string) bool {
	if ref == "" || strings.HasPrefix(ref, "//") || strings.HasPrefix(ref, "/\\") {
		return false
	}
	return strings.HasPrefix(ref, "/")
}

func handleFriendAction(c fiber.Ctx, action func(userID, targetID int) error, fallbackPath string) error {
	username := GetActiveUser(c)
	if username == "" {
		if c.Get("HX-Request") == "true" {
			c.Set("HX-Redirect", "/login")
			return c.SendStatus(fiber.StatusUnauthorized)
		}
		return c.Redirect().To("/login")
	}

	targetID, err := strconv.Atoi(c.Params("id"))
	if err != nil || targetID <= 0 {
		return c.Redirect().To("/")
	}

	if service.User == nil || service.Friend == nil {
		if fallbackPath != "" {
			return c.Redirect().To(fallbackPath)
		}
		return c.Redirect().To("/user/" + strconv.Itoa(targetID))
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		if c.Get("HX-Request") == "true" {
			c.Set("HX-Redirect", "/login")
			return c.SendStatus(fiber.StatusUnauthorized)
		}
		return c.Redirect().To("/login")
	}

	if err := action(user.ID, targetID); err == nil {
		notifyMessageUsers(user.ID, targetID)
	}

	if c.Get("HX-Request") == "true" {
		ref := c.Get("Referer")
		if strings.Contains(ref, "/user/") {
			targetUser, _ := service.User.GetUserByID(targetID)
			if targetUser != nil {
				friendStatus, _ := service.Friend.GetFriendStatus(user.ID, targetID)
				isFollowing, _ := service.User.IsFollowing(user.ID, targetID)
				return c.Render("components/profile/actions", fiber.Map{
					"ProfileUser":  targetUser,
					"CanTrade":     service.Trades.CanTrade(c.Context(), user.ID, targetUser.ID),
					"FriendStatus": friendStatus,
					"IsFollowing":  isFollowing,
					"IsOwnProfile": false,
					"IsLoggedIn":   true,
				})
			}
		}
		return c.SendString("")
	}

	ref := c.Get("Referer")
	if isSafeRedirect(ref) {
		return c.Redirect().To(ref)
	}
	if fallbackPath != "" {
		return c.Redirect().To(fallbackPath)
	}
	return c.Redirect().To("/user/" + strconv.Itoa(targetID))
}

func FriendsGet(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Redirect().To("/login")
	}
	if service.User == nil || service.Friend == nil {
		return c.Redirect().To("/")
	}
	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Redirect().To("/login")
	}

	idParam := c.Params("id")
	if idParam != "" {
		targetID, err := strconv.Atoi(idParam)
		if err == nil && targetID > 0 && targetID != user.ID {
			targetUser, err := service.User.GetUserByID(targetID)
			if err != nil || targetUser == nil {
				return c.Status(fiber.StatusNotFound).SendString("User not found")
			}
			friends, err := service.Friend.GetFriendsList(targetID)
			if err != nil {
				recordInternalError(c, err)
				return c.Status(fiber.StatusInternalServerError).SendString("Error loading friends list")
			}
			return Render(c, "pages/friends", fiber.Map{
				"Title":            targetUser.DisplayName + " (@" + targetUser.Username + ")'s Friends - WEMPOTEXIA",
				"ActiveTab":        "friends",
				"FriendsList":      friends,
				"IsOwnFriendsPage": false,
				"TargetUser":       targetUser,
			}, "layouts/main")
		}
	}

	incoming, outgoing, friends, err := service.Friend.GetFriendRequestsPageData(user.ID)
	if err != nil {
		recordInternalError(c, err)
		return c.Status(fiber.StatusInternalServerError).SendString("Error loading friend requests")
	}

	return Render(c, "pages/friends", fiber.Map{
		"Title":            "Friends & Requests - WEMPOTEXIA",
		"ActiveTab":        "requests",
		"IncomingRequests": incoming,
		"OutgoingRequests": outgoing,
		"FriendsList":      friends,
		"IsOwnFriendsPage": true,
	}, "layouts/main")
}

func FriendSendPost(c fiber.Ctx) error {
	return handleFriendAction(c, func(userID, targetID int) error {
		created, err := service.Friend.SendFriendRequest(userID, targetID)
		if err == nil && created {
			publishNotification("friend_request", userID, "/friends", targetID)
		}
		return err
	}, "")
}

func FriendAcceptPost(c fiber.Ctx) error {
	return handleFriendAction(c, service.Friend.AcceptFriendRequest, "")
}

func FriendDeclinePost(c fiber.Ctx) error {
	return handleFriendAction(c, service.Friend.DeclineFriendRequest, "/friends")
}

func FriendCancelPost(c fiber.Ctx) error {
	return handleFriendAction(c, service.Friend.CancelFriendRequest, "")
}

func FriendRemovePost(c fiber.Ctx) error {
	return handleFriendAction(c, service.Friend.RemoveFriend, "")
}

func FollowsGet(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Redirect().To("/login")
	}
	if service.User == nil {
		return c.SendStatus(fiber.StatusServiceUnavailable)
	}
	viewer, err := service.User.GetUserByUsername(username)
	if err != nil || viewer == nil {
		return c.Redirect().To("/login")
	}
	target := viewer
	if idParam := c.Params("id"); idParam != "" {
		id, err := strconv.Atoi(idParam)
		if err != nil || id <= 0 {
			return c.Status(fiber.StatusNotFound).SendString("User not found")
		}
		target, err = service.User.GetUserByID(id)
		if err != nil {
			recordInternalError(c, err)
			return c.SendStatus(fiber.StatusInternalServerError)
		}
		if target == nil {
			return c.Status(fiber.StatusNotFound).SendString("User not found")
		}
	}
	tab := c.Query("tab")
	if tab != "following" {
		tab = "followers"
	}
	followers, err := service.User.GetFollowList(target.ID, true)
	if err != nil {
		recordInternalError(c, err)
		return c.Status(fiber.StatusInternalServerError).SendString("Error loading follow list")
	}
	following, err := service.User.GetFollowList(target.ID, false)
	if err != nil {
		recordInternalError(c, err)
		return c.Status(fiber.StatusInternalServerError).SendString("Error loading follow list")
	}
	return Render(c, "pages/follows", fiber.Map{
		"Title":      "Followers - WEMPOTEXIA",
		"TargetUser": target,
		"ActiveTab":  tab,
		"Followers":  followers,
		"Following":  following,
	}, "layouts/main")
}

func FollowUserPost(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		if c.Get("HX-Request") == "true" {
			c.Set("HX-Redirect", "/login")
			return c.SendStatus(fiber.StatusUnauthorized)
		}
		return c.Redirect().To("/login")
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.SendStatus(fiber.StatusBadRequest)
	}
	if service.User == nil {
		return c.SendStatus(fiber.StatusServiceUnavailable)
	}
	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	if user.ID == id {
		return c.SendStatus(fiber.StatusBadRequest)
	}
	follow := strings.HasPrefix(c.Path(), "/follow/")
	created, err := service.User.SetFollowing(user.ID, id, follow)
	if err != nil {
		recordInternalError(c, err)
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	if created {
		publishNotification("follow", user.ID, "/follows/"+strconv.Itoa(id), id)
	}
	if c.Get("HX-Request") == "true" {
		count, err := service.User.GetFollowersCount(id)
		return c.Render("components/profile/follow_update", fiber.Map{
			"ProfileUser":    fiber.Map{"ID": id},
			"IsFollowing":    follow,
			"FollowersCount": count,
			"CountAvailable": err == nil,
		})
	}
	return c.Redirect().To("/user/" + strconv.Itoa(id))
}
