package handlers

import (
	"errors"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"wempotexia-frontend/backend/config"
	"wempotexia-frontend/backend/service"
)

func registerErrorField(msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "captcha"):
		return "captcha"
	case strings.Contains(lower, "username"):
		return "username"
	case strings.Contains(lower, "email"):
		return "email"
	case strings.Contains(lower, "match"):
		return "passwordconfirm"
	case strings.Contains(lower, "password"):
		return "password"
	default:
		return "form"
	}
}

func loginErrorField(msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "captcha"):
		return "captcha"
	case strings.Contains(lower, "password") || strings.Contains(lower, "invalid") || strings.Contains(lower, "required"):
		return "credentials"
	default:
		return "identifier"
	}
}

func SetHashedCookie(c fiber.Ctx, userID int) {
	if service.Auth == nil {
		return
	}
	encodedToken, err := service.Auth.CreateRememberToken(userID, 30*24*time.Hour)
	if err != nil {
		return
	}

	cookie := &fiber.Cookie{
		Name:     "wempotexia_remember",
		Value:    encodedToken,
		Expires:  time.Now().Add(30 * 24 * time.Hour),
		HTTPOnly: true,
		Secure:   config.Global.SessionSecure,
		SameSite: config.Global.SessionSameSite,
	}
	c.Cookie(cookie)
}

func AltchaGet(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Set("Pragma", "no-cache")
	c.Set("Expires", "0")

	challenge, err := service.Auth.GenerateAltchaChallenge()
	if err != nil {
		recordInternalError(c, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.JSON(challenge)
}

func LoginGet(c fiber.Ctx) error {
	if username := GetActiveUser(c); username != "" {
		if next := c.Query("next"); next != "" && isSafeNext(next) {
			return c.Redirect().To(next)
		}
		return c.Redirect().To("/")
	}
	return Render(c, "pages/login", fiber.Map{
		"Title": "Log In - WEMPOTEXIA",
		"Next":  c.Query("next"),
	}, "layouts/main")
}

func isSafeNext(next string) bool {
	if next == "" || next[0] != '/' {
		return false
	}
	if strings.ContainsAny(next, "\\\r\n\t") {
		return false
	}
	if len(next) >= 2 && next[1] == '/' {
		return false
	}
	parsed, err := url.Parse(next)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return false
	}
	if next == "/login" || next == "/register" || next == "/logout" {
		return false
	}
	return true
}

func LoginPost(c fiber.Ctx) error {
	if username := GetActiveUser(c); username != "" {
		return c.Redirect().To("/")
	}

	altchaPayload := c.FormValue("altcha")
	if err := service.Auth.VerifyAltcha(altchaPayload); err != nil {
		return Render(c, "pages/login", fiber.Map{
			"Title":      "Log In - WEMPOTEXIA",
			"Error":      err.Error(),
			"ErrorField": loginErrorField(err.Error()),
		}, "layouts/main")
	}

	identifier := c.FormValue("identifier")
	password := c.FormValue("password")
	next := c.FormValue("next")
	if next == "" {
		next = c.Query("next")
	}

	if identifier == "" || password == "" {
		return Render(c, "pages/login", fiber.Map{
			"Title":      "Log In - WEMPOTEXIA",
			"Error":      "Username/Email and Password are required",
			"ErrorField": "credentials",
			"Next":       next,
		}, "layouts/main")
	}

	user, ban, err := service.Auth.AuthenticateUser(identifier, password)
	if err != nil {
		return Render(c, "pages/login", fiber.Map{
			"Title":      "Log In - WEMPOTEXIA",
			"Error":      err.Error(),
			"ErrorField": loginErrorField(err.Error()),
			"Next":       next,
		}, "layouts/main")
	}

	sess := session.FromContext(c)
	if sess != nil {
		_ = sess.Regenerate()
		setAuthenticatedSession(sess, user.ID, user.Username)
	}

	SetHashedCookie(c, user.ID)

	if ban != nil {
		return redirectToBan(c)
	}
	if next != "" && isSafeNext(next) {
		return c.Redirect().To(next)
	}
	return c.Redirect().To("/")
}

func RegisterGet(c fiber.Ctx) error {
	if username := GetActiveUser(c); username != "" {
		if next := c.Query("next"); next != "" && isSafeNext(next) {
			return c.Redirect().To(next)
		}
		return c.Redirect().To("/")
	}
	userCount := 0
	if service.User != nil {
		userCount, _ = service.User.GetUserCount()
	}
	return Render(c, "pages/register", fiber.Map{
		"Title":     "Register - WEMPOTEXIA",
		"UserCount": userCount,
		"Next":      c.Query("next"),
	}, "layouts/main")
}

func RegisterPost(c fiber.Ctx) error {
	if username := GetActiveUser(c); username != "" {
		if next := c.FormValue("next"); next != "" && isSafeNext(next) {
			return c.Redirect().To(next)
		}
		if next := c.Query("next"); next != "" && isSafeNext(next) {
			return c.Redirect().To(next)
		}
		return c.Redirect().To("/")
	}

	userCount := 0
	if service.User != nil {
		userCount, _ = service.User.GetUserCount()
	}
	next := c.FormValue("next")
	if next == "" {
		next = c.Query("next")
	}

	ageConfirmed := c.FormValue("age_confirmed") == "1"
	termsAccepted := c.FormValue("terms_accepted") == "1"
	data := fiber.Map{
		"Title":         "Register - WEMPOTEXIA",
		"UserCount":     userCount,
		"Next":          next,
		"AgeConfirmed":  ageConfirmed,
		"TermsAccepted": termsAccepted,
	}
	renderError := func(field, message string) error {
		data["ErrorField"] = field
		data["Error"] = message
		return Render(c, "pages/register", data, "layouts/main")
	}
	if !ageConfirmed {
		c.Status(fiber.StatusBadRequest)
		return renderError("age_confirmed", "You must confirm that you are at least 14 years old.")
	}
	if !termsAccepted {
		c.Status(fiber.StatusBadRequest)
		return renderError("terms_accepted", "You must accept the Terms of Service to create an account.")
	}

	altchaPayload := c.FormValue("altcha")
	if err := service.Auth.VerifyAltcha(altchaPayload); err != nil {
		return renderError("captcha", err.Error())
	}

	username := c.FormValue("username")
	displayname := c.FormValue("displayname")
	email := c.FormValue("email")
	password := c.FormValue("password")
	passwordConfirm := c.FormValue("password_confirm")

	user, err := service.Auth.RegisterUser(username, displayname, email, password, passwordConfirm, c.IP())
	if err != nil {
		c.Status(submissionErrorStatus(err, fiber.StatusOK))
		return renderError(registerErrorField(err.Error()), err.Error())
	}

	sess := session.FromContext(c)
	if sess != nil {
		_ = sess.Regenerate()
		setAuthenticatedSession(sess, user.ID, user.Username)
	}

	SetHashedCookie(c, user.ID)

	if next != "" && isSafeNext(next) {
		return c.Redirect().To(next)
	}
	return c.Redirect().To("/")
}

func Logout(c fiber.Ctx) error {
	sess := session.FromContext(c)
	if sess != nil {
		_ = sess.Destroy()
	}

	cookieVal := c.Cookies("wempotexia_remember")
	if cookieVal != "" && service.Auth != nil {
		service.Auth.RevokeRememberToken(cookieVal)
	}

	cookie := &fiber.Cookie{
		Name:     "wempotexia_remember",
		Value:    "",
		Expires:  time.Now().Add(-24 * time.Hour),
		HTTPOnly: true,
		Secure:   config.Global.SessionSecure,
		SameSite: config.Global.SessionSameSite,
	}
	c.Cookie(cookie)

	return c.Redirect().To("/")
}

func ValidateUkey(c fiber.Ctx) error {
	apiKey := c.Get("X-Gameserver-Key")
	ukey := c.Query("ukey")

	user, err := service.Auth.ValidateUkey(apiKey, ukey)
	if err != nil {
		if errors.Is(err, service.ErrAccountBanned) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": err.Error()})
		}
		if err.Error() == "unauthorized" {
			log.Printf("GAMESERVER_AUTH: Key mismatch. Unauthorized request.")
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Unauthorized gameserver request",
			})
		}
		if err.Error() == "missing ukey" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "Missing ukey parameter",
			})
		}
		if err.Error() == "not found" {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error": "User not found",
			})
		}
		recordInternalError(c, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"uid":      user.ID,
		"username": user.Username,
	})
}
