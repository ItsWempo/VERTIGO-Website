package handlers

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/template/html/v3"
	"wempotexia-frontend/backend/models"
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
			models.PowerAssetCreator, models.PowerTrainee, models.PowerModerator, models.PowerHeadManager, models.PowerWempotexiaTeam,
		}},
		{"higher than owner viewing member", models.PowerOwner + 1, models.PowerMember, []int{
			models.PowerAssetCreator, models.PowerTrainee, models.PowerModerator, models.PowerHeadManager, models.PowerWempotexiaTeam, models.PowerOwner,
		}},
		{"team viewing member", models.PowerWempotexiaTeam, models.PowerMember, nil},
		{"owner viewing asset creator", models.PowerOwner, models.PowerAssetCreator, []int{
			models.PowerTrainee, models.PowerModerator, models.PowerHeadManager, models.PowerWempotexiaTeam,
		}},
		{"owner viewing trainee", models.PowerOwner, models.PowerTrainee, []int{
			models.PowerModerator, models.PowerHeadManager, models.PowerWempotexiaTeam,
		}},
		{"owner viewing team", models.PowerOwner, models.PowerWempotexiaTeam, nil},
		{"owner viewing owner", models.PowerOwner, models.PowerOwner, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			target := &models.User{ID: 42, Username: "testuser", Power: tt.targetPower}
			user := formatUserForAdmin(target, tt.viewerPower)
			var powers []int
			for _, role := range user.PromotionRoles {
				powers = append(powers, role.Power)
			}
			if !slices.Equal(powers, tt.roles) {
				t.Fatalf("promotion roles = %v, want %v", powers, tt.roles)
			}
			data := fiber.Map{
				"Users": []AdminUserView{user}, "TargetUser": user, "CSRF": "test-token", "ActiveTab": "users", "RoleFilters": adminRoleOptions,
				"TotalLogPages": 1, "TotalAssetPages": 1, "TotalShopItemPages": 1, "TotalBannerPages": 1, "TotalClanMediaPages": 1,
			}
			for _, page := range []string{"pages/admin", "pages/admin_user"} {
				var out bytes.Buffer
				if err := engine.Render(&out, page, data); err != nil {
					t.Fatal(err)
				}
				rendered := out.String()
				if page == "pages/admin" && !strings.Contains(rendered, fmt.Sprintf(`data-value="%d" onclick=`, models.PowerAssetCreator)) {
					t.Errorf("%s missing Asset creator filter", page)
				}
				if tt.targetPower == models.PowerAssetCreator && !strings.Contains(rendered, `class="adm-badge adm-badge-asset-creator">Asset creator</span>`) {
					t.Errorf("%s missing Asset creator badge", page)
				}
				hasOptions := len(tt.roles) > 0
				if got := strings.Contains(rendered, `action="/admin/users/42/promote"`); got != hasOptions {
					t.Errorf("%s promotion form present = %t, want %t", page, got, hasOptions)
				}
				if hasOptions && (!strings.Contains(rendered, `name="csrf" value="test-token"`) ||
					!strings.Contains(rendered, `<select name="role"`) || !strings.Contains(rendered, "selected disabled>Select role")) {
					t.Errorf("%s promotion form is missing its token or role selector", page)
				}
				for _, power := range tt.roles {
					option := fmt.Sprintf(`<option value="%d">%s</option>`, power, models.RoleDisplayName(power))
					if !strings.Contains(rendered, option) {
						t.Errorf("%s missing role option %s", page, option)
					}
				}
			}
		})
	}
}

func TestAssetCreatorPrivileges(t *testing.T) {
	creator := &models.User{ID: 42, Power: models.PowerAssetCreator}
	if !creator.HasAssetCreationPrivileges() || creator.HasAdminAccess() || creator.HasPower(models.PowerModerator) {
		t.Fatal("asset creator must have creation privileges with member-level admin and moderation access")
	}
	if models.CanGrantAdminRole(creator.Power, models.PowerAssetCreator) {
		t.Fatal("asset creator can grant the role")
	}
	if (&models.User{Power: models.PowerMember}).HasAssetCreationPrivileges() {
		t.Fatal("member has creation privileges without the role")
	}
	if !(&models.User{Power: models.PowerTrainee}).HasAssetCreationPrivileges() {
		t.Fatal("trainee lost creation privileges")
	}
	if !canModerateTarget(&models.User{ID: 43, Power: models.PowerModerator}, creator) {
		t.Fatal("moderator must be able to moderate an asset creator")
	}
}
