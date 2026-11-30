package handlers

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/database"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/renderer"
	"wempotexia-frontend/backend/repository"
	"wempotexia-frontend/backend/service"
)

func setAvatarRevalidate(c fiber.Ctx, modified time.Time) {
	c.Set("Content-Type", "image/png")
	c.Set("Cache-Control", "no-cache")
	c.Set("Last-Modified", modified.UTC().Format(http.TimeFormat))
}

func avatarNotModified(c fiber.Ctx, modified time.Time) bool {
	since, err := http.ParseTime(c.Get("If-Modified-Since"))
	return err == nil && !modified.Truncate(time.Second).After(since)
}

func revisedRenderPath(path, dir string, avatar *models.Avatar) string {
	if len(avatar.ShopMediaRevisions) == 0 {
		return path
	}
	hash := sha256.Sum256(fmt.Appendf(nil, "%+v", *avatar))
	base := strings.TrimSuffix(filepath.Base(path), ".png")
	return filepath.Join(dir, fmt.Sprintf("%s-%x.png", base, hash[:16]))
}

func writeRenderCache(path string, image []byte) {
	if len(image) == 0 || os.MkdirAll(filepath.Dir(path), 0755) != nil {
		return
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".render-")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(image)
	if closeErr := file.Close(); writeErr == nil && closeErr == nil {
		_ = os.Rename(file.Name(), path)
	}
}

func refreshAvatarRendersAsync(userID int) {
	if service.Avatar != nil {
		service.Avatar.InvalidateRenderCache(userID)
	}
	go func() {
		if database.DB == nil {
			return
		}
		avatar, filtered, err := repository.NewAvatarRepository(database.DB).GetAvatarForRender(userID)
		if err != nil || filtered {
			return
		}
		dir := service.AvatarRevisionCacheDir(userID)
		fullPath := revisedRenderPath(service.AvatarFullPath(userID), dir, avatar)
		headPath := revisedRenderPath(service.AvatarHeadPath(userID), dir, avatar)
		if imgBytes, err := renderer.RenderAvatar(avatar, ""); err == nil && len(imgBytes) > 0 {
			writeRenderCache(fullPath, imgBytes)
		}
		if imgBytes, err := renderer.RenderAvatar(avatar, "faces"); err == nil && len(imgBytes) > 0 {
			writeRenderCache(headPath, imgBytes)
		}
	}()
}

func serveAvatar(c fiber.Ctx, isHeadshot bool) error {
	idParam := strings.TrimSuffix(c.Params("id"), ".png")
	userID, err := strconv.Atoi(idParam)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid user ID")
	}

	avatar, filtered, err := repository.NewAvatarRepository(database.DB).GetAvatarForRender(userID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
	}
	revised := len(avatar.ShopMediaRevisions) > 0
	dir := service.AvatarRevisionCacheDir(userID)
	cachePathFull := revisedRenderPath(service.AvatarFullPath(userID), dir, avatar)
	cachePathHead := revisedRenderPath(service.AvatarHeadPath(userID), dir, avatar)
	setCacheHeaders := func(modified time.Time) {
		if revised {
			c.Set(fiber.HeaderContentType, "image/png")
			c.Set(fiber.HeaderCacheControl, "no-store")
		} else {
			setAvatarRevalidate(c, modified)
		}
	}

	targetCache := cachePathFull
	if isHeadshot {
		targetCache = cachePathHead
	}

	if !filtered {
		if fi, err := os.Stat(targetCache); err == nil && fi.Size() > 0 {
			if !revised && avatarNotModified(c, fi.ModTime()) {
				setCacheHeaders(fi.ModTime())
				return c.SendStatus(fiber.StatusNotModified)
			}
			if imgBytes, err := os.ReadFile(targetCache); err == nil && len(imgBytes) > 0 {
				setCacheHeaders(fi.ModTime())
				return c.Send(imgBytes)
			}
		}
	}

	if service.User == nil || database.DB == nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Database offline")
	}
	exists, err := service.User.UserExists(userID)
	if err != nil || !exists {
		return c.Status(fiber.StatusNotFound).SendString("User not found")
	}

	if filtered {
		previewType := ""
		if isHeadshot {
			previewType = "faces"
		}
		imgBytes, err := renderer.RenderAvatar(avatar, previewType)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
		}
		c.Set("Content-Type", "image/png")
		c.Set("Cache-Control", "no-store")
		return c.Send(imgBytes)
	}

	imgBytesFull, err := renderer.RenderAvatar(avatar, "")
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
	}

	imgBytesHead, err := renderer.RenderAvatar(avatar, "faces")
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
	}

	writeRenderCache(cachePathFull, imgBytesFull)
	writeRenderCache(cachePathHead, imgBytesHead)

	setCacheHeaders(time.Now())
	if isHeadshot {
		return c.Send(imgBytesHead)
	}
	return c.Send(imgBytesFull)
}

func AvatarGet(c fiber.Ctx) error {
	return serveAvatar(c, false)
}

func AvatarHeadshotGet(c fiber.Ctx) error {
	return serveAvatar(c, true)
}

func ShopRenderGet(c fiber.Ctx) error {
	rawType := c.Params("type")
	normType, _ := models.NormalizeShopCategory(rawType)
	if normType == "all" {
		normType = strings.ToLower(filepath.Base(strings.TrimSpace(rawType)))
	}
	if normType == "" || normType == "." || normType == ".." || strings.ContainsAny(normType, "/\\") {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid item type")
	}

	idParam := strings.TrimSuffix(c.Params("id"), ".png")
	itemID, err := strconv.Atoi(idParam)
	if err != nil || itemID <= 0 {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid item ID")
	}
	if known, _ := models.NormalizeShopCategory(normType); known == "all" {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid item type")
	}
	idParam = strconv.Itoa(itemID)
	media, err := shopMediaForRequest(c, itemID, true)
	if err != nil {
		return err
	}
	if media.category != "all" {
		normType = media.category
	}
	cachePath := filepath.Join("static", "renders", "shop", normType, idParam+".png")
	if media.revision != "" {
		cachePath = models.ShopMediaRevisionPath(itemID, media.revision, ".render.png")
	}
	if fi, err := os.Stat(cachePath); err == nil && fi.Size() > 0 {
		if imgBytes, err := os.ReadFile(cachePath); err == nil && len(imgBytes) > 0 {
			c.Set("Content-Type", "image/png")
			return c.Send(imgBytes)
		}
	}

	if media.category == "all" {
		if service.Shop == nil {
			return fiber.ErrServiceUnavailable
		}
		item, err := service.Shop.GetShopItemByID(itemID)
		if err != nil || item == nil {
			return fiber.ErrNotFound
		}
		normType = item.Type
	}

	imgBytes, err := renderer.RenderShopItem(normType, itemID, media.revision)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
	}

	writeRenderCache(cachePath, imgBytes)

	c.Set("Content-Type", "image/png")
	return c.Send(imgBytes)
}

func AvatarOutfitGet(c fiber.Ctx) error {
	idParam := strings.TrimSuffix(c.Params("id"), ".png")
	outfitID, err := strconv.Atoi(idParam)
	if err != nil || outfitID <= 0 {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid outfit ID")
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	avatar, filtered, err := repository.NewAvatarRepository(database.DB).GetOutfitForRender(outfitID)
	if err != nil {
		recordInternalError(c, err)
		return fiber.ErrInternalServerError
	}
	if avatar == nil {
		return fiber.ErrNotFound
	}

	cachePath := filepath.Join("static", "renders", "outfits", strconv.Itoa(outfitID)+".png")
	cachePath = revisedRenderPath(cachePath, service.OutfitRevisionCacheDir(outfitID), avatar)
	if !filtered {
		if imgBytes, err := os.ReadFile(cachePath); err == nil && len(imgBytes) > 0 {
			c.Set("Content-Type", "image/png")
			return c.Send(imgBytes)
		}
	}

	imgBytes, err := renderer.RenderAvatar(avatar, "")
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
	}

	if !filtered {
		writeRenderCache(cachePath, imgBytes)
	}

	c.Set("Content-Type", "image/png")
	return c.Send(imgBytes)
}

func AvatarDataGet(c fiber.Ctx) error {
	idParam := strings.TrimSuffix(c.Params("id"), ".png")
	userID, err := strconv.Atoi(idParam)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid user ID"})
	}

	var avatarData *models.Avatar
	if service.Avatar != nil {
		avatarData, _ = service.Avatar.GetAvatar(userID)
	}

	headColor, larmColor, rarmColor, torsoColor, llegColor, rlegColor := models.DefaultHeadColor, models.DefaultArmColor, models.DefaultArmColor, models.DefaultTorsoColor, models.DefaultLegColor, models.DefaultLegColor
	face, shirt, pants, tshirt, tool, hat1, hat2, hat3, hat4, hat5 := 0, 0, 0, 0, 0, 0, 0, 0, 0, 0

	if avatarData != nil {
		headColor = avatarData.HeadColor
		larmColor = avatarData.LArmColor
		rarmColor = avatarData.RArmColor
		torsoColor = avatarData.TorsoColor
		llegColor = avatarData.LLegColor
		rlegColor = avatarData.RLegColor
		face = avatarData.Face
		shirt = avatarData.Shirt
		pants = avatarData.Pants
		tshirt = avatarData.TShirt
		tool = avatarData.Tool
		hat1 = avatarData.Hat1
		hat2 = avatarData.Hat2
		hat3 = avatarData.Hat3
		hat4 = avatarData.Hat4
		hat5 = avatarData.Hat5
	}

	formatColor := func(hex string) string {
		if !strings.HasPrefix(hex, "#") {
			return "#" + hex
		}
		return hex
	}

	return c.JSON(fiber.Map{
		"head_color":  formatColor(headColor),
		"torso_color": formatColor(torsoColor),
		"larm_color":  formatColor(larmColor),
		"rarm_color":  formatColor(rarmColor),
		"lleg_color":  formatColor(llegColor),
		"rleg_color":  formatColor(rlegColor),
		"face_id":     face,
		"shirt":       shirt,
		"pants":       pants,
		"tshirt":      tshirt,
		"tool":        tool,
		"hat1":        hat1,
		"hat2":        hat2,
		"hat3":        hat3,
		"hat4":        hat4,
		"hat5":        hat5,
	})
}

func AvatarEditorPage(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		if c.Get("HX-Request") == "true" {
			c.Set("HX-Redirect", "/login")
			return c.SendStatus(fiber.StatusUnauthorized)
		}
		return c.Redirect().To("/login")
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Redirect().To("/login")
	}

	var avatarData *models.Avatar
	if service.Avatar != nil {
		avatarData, _ = service.Avatar.GetAvatar(user.ID)
	}
	if avatarData == nil {
		avatarData = models.DefaultAvatar(user.ID)
	}

	var inventory []*models.InventoryItem
	var equipped []*models.InventoryItem
	var outfits []*models.Outfit
	if service.Avatar != nil {
		inventory, _ = service.Avatar.GetInventory(user.ID, "all", "")
		equipped, _ = service.Avatar.GetEquippedItems(user.ID)
		outfits, _ = service.Avatar.GetOutfits(user.ID)
	}

	return Render(c, "pages/avatar", fiber.Map{
		"Title":     "Avatar Editor - WEMPOTEXIA",
		"User":      user,
		"Avatar":    avatarData,
		"Inventory": inventory,
		"Equipped":  equipped,
		"Outfits":   outfits,
		"ActiveCat": "all",
	}, "layouts/main")
}

func AvatarUpdateColorsPost(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "User not found"})
	}

	bodyPart := c.FormValue("part")
	colorHex := c.FormValue("color")

	if bodyPart == "" || colorHex == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Missing part or color"})
	}

	if service.Avatar != nil {
		if err := service.Avatar.UpdateBodyColor(user.ID, bodyPart, colorHex); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
	}
	refreshAvatarRendersAsync(user.ID)

	return c.JSON(fiber.Map{
		"success":    true,
		"user_id":    user.ID,
		"part":       bodyPart,
		"color":      colorHex,
		"render_url": fmt.Sprintf("/avatar/%d.png", user.ID),
	})
}

func AvatarWearItemPost(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "User not found"})
	}

	itemType := c.FormValue("type")
	itemID, err := strconv.Atoi(c.FormValue("id"))
	if err != nil || itemID <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid item ID"})
	}

	if service.Avatar != nil {
		if err := service.Avatar.EquipItem(user.ID, itemType, itemID); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
	}
	refreshAvatarRendersAsync(user.ID)

	return c.JSON(fiber.Map{
		"success":    true,
		"user_id":    user.ID,
		"item_type":  itemType,
		"item_id":    itemID,
		"render_url": fmt.Sprintf("/avatar/%d.png", user.ID),
	})
}

func AvatarUnwearItemPost(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "User not found"})
	}

	itemType := c.FormValue("type")
	itemID, err := strconv.Atoi(c.FormValue("id"))
	if err != nil || itemID <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid item ID"})
	}

	if service.Avatar != nil {
		if err := service.Avatar.UnequipItem(user.ID, itemType, itemID); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
	}
	refreshAvatarRendersAsync(user.ID)

	return c.JSON(fiber.Map{
		"success":    true,
		"user_id":    user.ID,
		"item_type":  itemType,
		"item_id":    itemID,
		"render_url": fmt.Sprintf("/avatar/%d.png", user.ID),
	})
}

func AvatarInventoryAPI(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "User not found"})
	}

	category := c.Query("category", "all")
	search := c.Query("q", "")

	if service.Avatar == nil {
		return c.JSON([]*models.InventoryItem{})
	}

	inventory, err := service.Avatar.GetInventory(user.ID, category, search)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(inventory)
}

func AvatarWearingAPI(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "User not found"})
	}

	if service.Avatar == nil {
		return c.JSON([]*models.InventoryItem{})
	}

	equipped, err := service.Avatar.GetEquippedItems(user.ID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(equipped)
}

func AvatarSaveOutfitPost(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "User not found"})
	}

	name := c.FormValue("name")
	if service.Avatar == nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Avatar service unavailable"})
	}

	outfit, err := service.Avatar.CreateOutfit(user.ID, name)
	if err != nil {
		return c.Status(submissionErrorStatus(err, fiber.StatusBadRequest)).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{
		"success": true,
		"outfit":  outfit,
	})
}

func AvatarWearOutfitPost(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "User not found"})
	}

	outfitID, err := strconv.Atoi(c.FormValue("id"))
	if err != nil || outfitID <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid outfit ID"})
	}

	if service.Avatar == nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Avatar service unavailable"})
	}

	if err := service.Avatar.WearOutfit(user.ID, outfitID); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	refreshAvatarRendersAsync(user.ID)

	return c.JSON(fiber.Map{
		"success":    true,
		"user_id":    user.ID,
		"render_url": fmt.Sprintf("/avatar/%d.png", user.ID),
	})
}

func AvatarDeleteOutfitPost(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "User not found"})
	}

	outfitID, err := strconv.Atoi(c.FormValue("id"))
	if err != nil || outfitID <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid outfit ID"})
	}

	if service.Avatar == nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Avatar service unavailable"})
	}

	if err := service.Avatar.DeleteOutfit(user.ID, outfitID); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{
		"success":   true,
		"outfit_id": outfitID,
	})
}

func AvatarOutfitsAPI(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "User not found"})
	}

	if service.Avatar == nil {
		return c.JSON([]*models.Outfit{})
	}

	outfits, err := service.Avatar.GetOutfits(user.ID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(outfits)
}

func AvatarReRenderPost(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "User not found"})
	}

	if service.Avatar != nil {
		refreshAvatarRendersAsync(user.ID)
	}

	return c.JSON(fiber.Map{
		"success":    true,
		"user_id":    user.ID,
		"render_url": fmt.Sprintf("/avatar/%d.png", user.ID),
	})
}
