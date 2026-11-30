package handlers

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/service"
)

func isAJAXRequest(c fiber.Ctx) bool {
	return c.Get("X-Requested-With") == "XMLHttpRequest" ||
		strings.Contains(c.Get("Accept"), "application/json")
}

func getSettingsUser(c fiber.Ctx) (*models.User, error) {
	if GetActiveUser(c) == "" {
		return nil, fiber.ErrUnauthorized
	}
	if service.User == nil {
		return nil, errors.New("Database offline")
	}
	userID, ok := session.FromContext(c).Get("user_id").(int)
	if !ok {
		return nil, fiber.ErrUnauthorized
	}
	user, err := service.User.GetUserByID(userID)
	if err != nil || user == nil {
		return nil, fiber.ErrUnauthorized
	}
	return user, nil
}

func handleSettingsResponse(c fiber.Ctx, err error, successMsg string, extra fiber.Map) error {
	if err != nil {
		if errors.Is(err, fiber.ErrUnauthorized) {
			if isAJAXRequest(c) {
				return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
			}
			return c.Redirect().To("/login")
		}
		if isAJAXRequest(c) {
			return c.Status(submissionErrorStatus(err, fiber.StatusBadRequest)).JSON(fiber.Map{"error": err.Error()})
		}
		return c.Redirect().To("/settings?error=" + url.QueryEscape(err.Error()))
	}

	if isAJAXRequest(c) {
		res := fiber.Map{"success": successMsg}
		for k, v := range extra {
			res[k] = v
		}
		return c.JSON(res)
	}
	return c.Redirect().To("/settings?success=" + successMsg)
}

func SettingsGet(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return c.Redirect().To("/login")
	}

	changesLeft := 2
	if left, err := service.User.GetUsernameChangesLeft(user.ID); err == nil {
		changesLeft = left
	}

	var userMusicID int64
	if user.MusicID.Valid && user.MusicID.Int64 > 0 {
		userMusicID = user.MusicID.Int64
	}

	var liveBanner, pendingBanner *models.Banner
	if service.Banner != nil {
		liveBanner, _ = service.Banner.GetApprovedBanner(user.ID)
		pendingBanner, _ = service.Banner.GetPendingBanner(user.ID)
	}
	bannerEdit := pendingBanner
	if bannerEdit == nil {
		bannerEdit = liveBanner
	}
	bannerEffect := models.NormalizeBannerEffect(user.BannerEffect)

	profileUser := user
	friends, followers, following := 0, 0, 0
	if data, _, f, fo, fi, err := service.User.GetProfileData(user.ID, user.Username); err == nil && data != nil {
		profileUser = data
		friends, followers, following = f, fo, fi
	}

	tradesEnabled, tradeErr := service.Trades.Preference(c.Context(), user.ID)
	return Render(c, "pages/settings", fiber.Map{
		"Title":               "Settings - WEMPOTEXIA",
		"Error":               c.Query("error"),
		"Success":             c.Query("success"),
		"ActiveTab":           c.Query("tab", "account"),
		"UserBio":             user.Description,
		"UserPronouns":        user.Pronouns,
		"UserSocials":         user.ParsedSocials(),
		"UserMusicID":         userMusicID,
		"CurUsername":         user.Username,
		"CurDisplayName":      user.DisplayName,
		"ProfileUser":         profileUser,
		"FriendsCount":        friends,
		"FollowersCount":      followers,
		"FollowingCount":      following,
		"UsernameChangesLeft": changesLeft,
		"DisableAutoplay":     user.DisableAutoplay,
		"ReducedMotion":       user.ReducedMotion,
		"DisableBgdim":        user.DisableBgdim,
		"HideInventory":       user.HideInventory,
		"TradePreferences":    service.Trades != nil && tradeErr == nil,
		"TradesEnabled":       tradesEnabled,
		"TradeSaved":          c.Query("trade_saved") == "1",
		"EnableOneko":         user.EnableOneko,
		"CustomCSS":           user.CustomCSS.String,
		"BannerLive":          liveBanner,
		"BannerPending":       pendingBanner,
		"BannerEdit":          bannerEdit,
		"BannerFilter":        models.BannerEffectFilter(bannerEffect),
		"BannerEffect":        bannerEffect,
		"BannerEffectName":    models.BannerEffectName(bannerEffect),
		"BannerTextBg":        user.BannerTextBg,
		"BannerTextBgColor":   user.BannerTextBgColor,
		"BannerTextBgBorder":  user.BannerTextBgBorder,
		"BannerTextBgText":    user.BannerTextBgText,
		"BannerTextBgOpacity": user.BannerTextBgOpacity,
	}, "layouts/main")
}

func SettingsDisplayNamePost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	newDisplayName := c.FormValue("displayname")
	err = service.User.ChangeDisplayName(user.ID, newDisplayName)
	return handleSettingsResponse(c, err, "Display name changed successfully", fiber.Map{"displayname": newDisplayName})
}

func SettingsUsernamePost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	sess := session.FromContext(c)
	if sess == nil {
		return handleSettingsResponse(c, fiber.ErrUnauthorized, "", nil)
	}

	newUsername := c.FormValue("username")
	if err := service.User.ChangeUsername(user.ID, user.Username, newUsername); err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	setAuthenticatedSession(sess, user.ID, newUsername)
	SetHashedCookie(c, user.ID)

	updatedUser, _ := service.User.GetUserByID(user.ID)
	newBucks := user.Bucks - 100
	if updatedUser != nil {
		newBucks = updatedUser.Bucks
	}

	changesLeft := 0
	if left, err := service.User.GetUsernameChangesLeft(user.ID); err == nil {
		changesLeft = left
	}

	return handleSettingsResponse(c, nil, "Username changed successfully", fiber.Map{
		"username":     newUsername,
		"bucks":        newBucks,
		"changes_left": changesLeft,
	})
}

func SettingsPasswordPost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	err = service.User.ChangePassword(user.ID, c.FormValue("current_password"), c.FormValue("new_password"), c.FormValue("retype_password"))
	if err == nil {
		if sess := session.FromContext(c); sess != nil {
			_ = sess.Regenerate()
		}
		if c.Cookies("wempotexia_remember") != "" {
			SetHashedCookie(c, user.ID)
		}
	}
	return handleSettingsResponse(c, err, "Password updated successfully", nil)
}

func SettingsBioPost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	bio := c.FormValue("bio")
	err = service.User.UpdateBio(user.ID, bio)
	return handleSettingsResponse(c, err, "Bio updated successfully", fiber.Map{"bio": bio})
}

func SettingsPronounsPost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	pronouns := c.FormValue("pronouns")
	err = service.User.UpdatePronouns(user.ID, pronouns)
	return handleSettingsResponse(c, err, "Pronouns saved successfully", fiber.Map{"pronouns": pronouns})
}

func SettingsSocialsPost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	socialsMap := make(map[string]string)
	if user.Socials != "" {
		_ = json.Unmarshal([]byte(user.Socials), &socialsMap)
	}

	reqPlatform := strings.ToLower(strings.TrimSpace(c.FormValue("platform")))
	reqValue := strings.TrimSpace(c.FormValue("value"))

	var submitted []string
	if reqPlatform != "" {
		if reqValue == "" {
			delete(socialsMap, reqPlatform)
		} else {
			if slices.Contains(service.AllowedSocialPlatforms, reqPlatform) && reqValue != socialsMap[reqPlatform] {
				submitted = append(submitted, reqValue[:min(len(reqValue), 120)])
			}
			socialsMap[reqPlatform] = reqValue
		}
	} else {
		for _, p := range service.AllowedSocialPlatforms {
			val := strings.TrimSpace(c.FormValue(p))
			if val != "" {
				if val != socialsMap[p] {
					submitted = append(submitted, val[:min(len(val), 120)])
				}
				socialsMap[p] = val
			} else if c.FormValue("batch") == "true" {
				delete(socialsMap, p)
			}
		}
	}

	if err := service.CheckSubmissionText(c.Context(), submitted...); err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}
	err = service.User.UpdateSocials(user.ID, socialsMap)
	return handleSettingsResponse(c, err, "Social links saved successfully", nil)
}

func SettingsMusicPost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	trackIDStr := c.FormValue("track_id")
	if trackIDStr == "" {
		trackIDStr = c.FormValue("music_id")
	}
	trackID, err := strconv.ParseInt(trackIDStr, 10, 64)
	if err != nil || trackID <= 0 {
		return handleSettingsResponse(c, errors.New("Invalid track ID"), "", nil)
	}

	err = service.User.UpdateMusicID(user.ID, trackID)
	return handleSettingsResponse(c, err, "Profile music updated successfully", fiber.Map{"music_id": trackID})
}

func SettingsMusicRemovePost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	err = service.User.UpdateMusicID(user.ID, 0)
	return handleSettingsResponse(c, err, "Profile music removed successfully", fiber.Map{"music_id": 0})
}

func SettingsPersonalizationPost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	disableAutoplay := c.FormValue("disable_autoplay") != ""
	reducedMotion := c.FormValue("reduced_motion") != ""
	disableBgdim := c.FormValue("disable_bgdim") != ""
	enableOneko := c.FormValue("enable_oneko") != ""
	customCSS := service.SanitizeCustomCSS(c.FormValue("custom_css"))
	if customCSS != user.CustomCSS.String {
		if err := service.CheckSubmissionText(c.Context(), customCSS); err != nil {
			return handleSettingsResponse(c, err, "", nil)
		}
	}

	err = service.User.UpdatePersonalization(user.ID, disableAutoplay, reducedMotion, disableBgdim, enableOneko, customCSS)
	return handleSettingsResponse(c, err, "Personalization saved successfully", fiber.Map{
		"disable_autoplay": disableAutoplay,
		"reduced_motion":   reducedMotion,
		"disable_bgdim":    disableBgdim,
		"enable_oneko":     enableOneko,
		"custom_css":       customCSS,
	})
}

func SettingsPrivacyPost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return handleSettingsResponse(c, err, "", nil)
	}

	hideInventory := c.FormValue("hide_inventory") != ""

	err = service.User.UpdatePrivacy(user.ID, hideInventory)
	return handleSettingsResponse(c, err, "Privacy preferences saved successfully", fiber.Map{
		"hide_inventory": hideInventory,
	})
}
