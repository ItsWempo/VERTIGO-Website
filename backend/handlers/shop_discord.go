package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"wempotexia-frontend/backend/config"
	"wempotexia-frontend/backend/models"
)

var shopDiscordClient = &http.Client{
	Timeout: 5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func shopDiscordWebhookURL(admin *models.User) string {
	if admin == nil || !admin.HasPower(models.PowerModerator) || config.Global == nil {
		return ""
	}
	return config.Global.DiscordShopWebhookURL
}

func postShopDiscordAnnouncement(webhookURL, siteURL string, item *models.ShopItem) error {
	category, _ := models.NormalizeShopCategory(item.Type)
	switch category {
	case "hat", "gear", "faces":
	default:
		return nil
	}

	endpoint, err := url.Parse(webhookURL)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") {
		return errors.New("invalid Discord shop webhook URL")
	}
	query := endpoint.Query()
	query.Set("wait", "true")
	endpoint.RawQuery = query.Encode()

	color := 0x7423CB
	author := "New item!"
	lines := make([]string, 0, 3)
	if description := strings.TrimSpace(item.Description); description != "" {
		lines = append(lines, description)
	}
	if item.IsSpecial() {
		color = 0xF5A623
		author += " · Special"
		lines = append(lines, fmt.Sprintf("**%d in stock**", item.OriginalStock))
	}

	prices := make([]string, 0, 2)
	if item.Bucks > 0 {
		prices = append(prices, fmt.Sprintf("<:vertices:1576998379139891351> %d Vertices", item.Bucks))
	}
	if item.Bits > 0 {
		prices = append(prices, fmt.Sprintf("<:ticket:1576998379139891351> %d Tickets", item.Bits))
	}
	if len(prices) == 0 {
		prices = append(prices, "Free")
	}
	lines = append(lines, strings.Join(prices, " · "))

	embed := map[string]any{
		"author":      map[string]string{"name": author},
		"title":       item.Name,
		"url":         fmt.Sprintf("%s/shop/item/%d", siteURL, item.ID),
		"color":       color,
		"description": strings.Join(lines, "\n\n"),
		"image":       map[string]string{"url": fmt.Sprintf("%s/api/v1/avatar/shop/%s/%d.png", siteURL, category, item.ID)},
	}
	payload, err := json.Marshal(map[string]any{
		"embeds":           []any{embed},
		"allowed_mentions": map[string][]string{"parse": {}},
	})
	if err != nil {
		return err
	}

	response, err := shopDiscordClient.Post(endpoint.String(), "application/json", bytes.NewReader(payload))
	if err != nil {
		return errors.New("Discord shop webhook request failed")
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Discord shop webhook returned HTTP %d", response.StatusCode)
	}
	return nil
}
