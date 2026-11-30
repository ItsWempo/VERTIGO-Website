package handlers

import (
	"log"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/config"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/service"
)

const gamesPreviewTitle = "RaveEngine is almost here"

func gamesAvailable() bool {
	return config.Global.IsSiteLockActive()
}

func GamesPreviewPage(c fiber.Ctx) error {
	if gamesAvailable() {
		return c.Next()
	}
	var games []*models.Game
	if service.Game != nil {
		var err error
		games, err = service.Game.GetPublicGames()
		if err != nil {
			log.Printf("GamesPreviewPage: could not load games: %v", err)
		}
	}
	c.Set("Cache-Control", "no-store")
	c.Vary("HX-Request")
	return Render(c, "pages/games_preview", fiber.Map{
		"Title":        gamesPreviewTitle + " - WEMPOTEXIA",
		"Heading":      gamesPreviewTitle,
		"Partial":      c.Get("HX-Request") == "true",
		"Games":        games,
		"GamePreviews": true,
	})
}

func RequireGamesAvailable(c fiber.Ctx) error {
	if gamesAvailable() {
		return c.Next()
	}
	return gamesUnavailable(c)
}

func gamesUnavailable(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": gamesPreviewTitle})
}
