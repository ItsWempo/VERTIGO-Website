package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wempotexia-frontend/backend/models"
)

func TestShopDiscordAnnouncement(t *testing.T) {
	type announcement struct {
		Embeds []struct {
			Author      struct{ Name string }
			Title       string
			URL         string
			Color       int
			Description string
			Image       struct{ URL string }
		}
		AllowedMentions struct{ Parse []string } `json:"allowed_mentions"`
	}
	requests := make(chan announcement, 5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Query().Get("wait") != "true" || r.URL.Query().Get("thread_id") != "123" {
			t.Error("expected a confirmed POST to the configured thread")
		}
		var payload announcement
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("invalid webhook payload: %v", err)
		}
		requests <- payload
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	siteURL := "https://shop.example"
	webhookURL := server.URL + "?thread_id=123"
	for _, category := range []string{"tshirts", "shirts", "pants"} {
		if err := postShopDiscordAnnouncement(webhookURL, siteURL, &models.ShopItem{Type: category}); err != nil {
			t.Fatal(err)
		}
	}
	if len(requests) != 0 {
		t.Fatal("received an announcement for clothing")
	}

	item := &models.ShopItem{ID: 42, Name: "Star Hat", Type: "hat"}
	for _, special := range []bool{false, true} {
		if special {
			item.Special, item.OriginalStock = "true", 25
			item.Description, item.Bucks, item.Bits = "A bright hat.", 50, 10
		}
		if err := postShopDiscordAnnouncement(webhookURL, siteURL, item); err != nil {
			t.Fatal(err)
		}
		var payload announcement
		select {
		case payload = <-requests:
		default:
			t.Fatal("expected a webhook request for a hat")
		}
		if len(payload.Embeds) != 1 || payload.AllowedMentions.Parse == nil || len(payload.AllowedMentions.Parse) != 0 {
			t.Fatalf("expected one embed with mentions disabled: %+v", payload)
		}
		embed := payload.Embeds[0]
		if embed.Title != "Star Hat" || embed.URL != siteURL+"/shop/item/42" || embed.Image.URL != siteURL+"/api/v1/avatar/shop/hat/42.png" {
			t.Fatalf("unexpected item links or title: %+v", embed)
		}
		if !special {
			if embed.Author.Name != "New item!" || embed.Color != 0x7423CB || embed.Description != "Free" {
				t.Fatalf("unexpected regular item embed: %+v", embed)
			}
			continue
		}
		if embed.Author.Name != "New item! · Special" || embed.Color != 0xF5A623 {
			t.Fatalf("unexpected Special styling: %+v", embed)
		}
		for _, text := range []string{"A bright hat.", "25 in stock", "<:vertices:1576998379139891351> 50 Vertices", "<:ticket:1576998379139891351> 10 Tickets"} {
			if !strings.Contains(embed.Description, text) {
				t.Errorf("Special embed is missing %q", text)
			}
		}
	}
}
