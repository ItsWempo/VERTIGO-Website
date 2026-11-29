package handlers

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/template/html/v3"
	"vertexia-frontend/backend/models"
)

func TestAdminPromotionControls(t *testing.T) {
	engine := html.New("../../views", ".html")
	for _, tt := range []struct {
		name        string
		viewerPower int
		targetPower int
		roles       []int
	}{
		{"owner viewing member", models.PowerOwner, models.PowerMember, []int{
			models.PowerTrainee, models.PowerModerator, models.PowerHeadManager, models.PowerVertexiaTeam,
		}},
		{"higher than owner viewing member", models.PowerOwner + 1, models.PowerMember, []int{
			models.PowerTrainee, models.PowerModerator, models.PowerHeadManager, models.PowerVertexiaTeam, models.PowerOwner,
		}},
		{"team viewing member", models.PowerVertexiaTeam, models.PowerMember, nil},
		{"owner viewing trainee", models.PowerOwner, models.PowerTrainee, []int{
			models.PowerModerator, models.PowerHeadManager, models.PowerVertexiaTeam,
		}},
		{"owner viewing team", models.PowerOwner, models.PowerVertexiaTeam, nil},
		{"owner viewing owner", models.PowerOwner, models.PowerOwner, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			user := formatUserForAdmin(&models.User{ID: 42, Username: "testuser", Power: tt.targetPower}, tt.viewerPower)
			var powers []int
			for _, role := range user.PromotionRoles {
				powers = append(powers, role.Power)
			}
			if !slices.Equal(powers, tt.roles) {
				t.Fatalf("promotion roles = %v, want %v", powers, tt.roles)
			}
			data := fiber.Map{
				"Users": []AdminUserView{user}, "TargetUser": user, "CSRF": "test-token", "ActiveTab": "users",
				"TotalLogPages": 1, "TotalAssetPages": 1, "TotalShopItemPages": 1, "TotalBannerPages": 1, "TotalClanMediaPages": 1,
			}
			for _, page := range []string{"pages/admin", "pages/admin_user"} {
				var out bytes.Buffer
				if err := engine.Render(&out, page, data); err != nil {
					t.Fatal(err)
				}
				rendered := out.String()
				hasOptions := len(tt.roles) > 0
				if got := strings.Contains(rendered, `action="/admin/users/42/promote"`); got != hasOptions {
					t.Errorf("%s promotion form present = %t, want %t", page, got, hasOptions)
				}
				if hasOptions && (!strings.Contains(rendered, `name="csrf" value="test-token"`) ||
					!strings.Contains(rendered, `<select name="role"`) || !strings.Contains(rendered, "selected disabled>Select role")) {
					t.Errorf("%s promotion form is missing its token or role selector", page)
				}
				for _, power := range tt.roles {
					option := fmt.Sprintf(`<option value="%d">%s</option>`, power, (&models.User{Power: power}).RoleDisplayName())
					if !strings.Contains(rendered, option) {
						t.Errorf("%s missing role option %s", page, option)
					}
				}
			}
		})
	}
}
