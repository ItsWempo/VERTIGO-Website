package handlers

import (
	"bytes"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/template/html/v3"

	"wempotexia-frontend/backend/models"
)

func TestCollectionsTemplate(t *testing.T) {
	engine := html.New("../../views", ".html")
	if err := engine.Load(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ tab, title, grid, create string }{
		{"assets", "My Assets", "assetGrid", "/create?type=asset"},
		{"items", "My Items", "itemGrid", "/create?type=shop"},
		{"games", "My Games", "myGamesGrid", "/create?type=game"},
		{"clans", "My Clans", "myClansGrid", "/create?type=clan"},
	} {
		t.Run(tc.tab, func(t *testing.T) {
			var out bytes.Buffer
			data := fiber.Map{
				"ActiveTab": tc.tab,
				"AssetV":    "1",
				"Assets":    []models.Asset{{ID: 43, Name: "Test image", Type: "image"}},
				"Items":     []models.ShopItem{{ID: 42, Name: "Test hat", Type: "hat"}},
			}
			if err := engine.Render(&out, "pages/assets", data); err != nil {
				t.Fatal(err)
			}
			rendered := out.String()
			for _, want := range []string{tc.title, `id="` + tc.grid + `"`, tc.create, "/create/assets?tab=items", "/create/assets?tab=games", "/create/assets?tab=clans"} {
				if !strings.Contains(rendered, want) {
					t.Errorf("missing %q", want)
				}
			}
			for _, panel := range []string{"assets", "items", "games", "clans"} {
				if !strings.Contains(rendered, `id="collection-`+panel+`"`) {
					t.Errorf("missing %s panel", panel)
				}
			}
			if !strings.Contains(rendered, `id="collection-`+tc.tab+`" class="settabcntnt active"`) {
				t.Errorf("%s panel not active", tc.tab)
			}
			if strings.Contains(rendered, `hx-get="/create/assets?tab=`) {
				t.Error("tab navigation should not request the page")
			}
			if strings.Count(rendered, `aria-current="page"`) != 1 {
				t.Error("expected exactly one active tab")
			}
			for _, editor := range []string{"/create/assets/43/edit", "/create/items/42/edit"} {
				if !strings.Contains(rendered, `<a class="shp-card" href="`+editor+`"`) {
					t.Errorf("missing editor link %s", editor)
				}
			}
		})
	}
}

func TestCollectionsRequireLogin(t *testing.T) {
	app := fiber.New()
	app.Get("/create/assets", AssetsPage)
	for _, tab := range []string{"assets", "items", "games", "clans"} {
		resp, err := app.Test(httptest.NewRequest("GET", "/create/assets?tab="+tab, nil))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.Header.Get("Location") != "/login" {
			t.Errorf("%s: got redirect %q", tab, resp.Header.Get("Location"))
		}
	}
}

func TestCreationEditFileFields(t *testing.T) {
	engine := html.New("../../views", ".html")
	for _, tc := range []struct {
		name string
		edit creationEdit
		want []string
	}{
		{"image", creationEdit{FileAccept: ".png"}, []string{`name="file"`}},
		{"mesh", creationEdit{FileAccept: ".obj", TextureAccept: ".png", HasTexture: true},
			[]string{`name="file"`, `name="texture"`, `name="remove_texture"`}},
		{"shop clothing", creationEdit{ViewPath: "/shop/item/1", FileAccept: "image/png,image/jpeg"},
			[]string{`name="file"`, `name="bucks"`, `name="bits"`}},
		{"shop hat", creationEdit{ViewPath: "/shop/item/1", FileAccept: ".obj", TextureAccept: "image/png,image/jpeg"},
			[]string{`name="file"`, `name="texture"`, `name="bucks"`, `name="bits"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := engine.Render(&out, "pages/editcreation", fiber.Map{"Edit": tc.edit}); err != nil {
				t.Fatal(err)
			}
			rendered := out.String()
			if got := strings.Contains(rendered, `enctype="multipart/form-data"`); got != (len(tc.want) > 0) {
				t.Errorf("multipart form = %t, want %t", got, len(tc.want) > 0)
			}
			for _, field := range []string{`name="file"`, `name="texture"`, `name="remove_texture"`, `name="bucks"`, `name="bits"`} {
				want := slices.Contains(tc.want, field)
				if got := strings.Contains(rendered, field); got != want {
					t.Errorf("%s present = %t, want %t", field, got, want)
				}
			}
		})
	}
}
