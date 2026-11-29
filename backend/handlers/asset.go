package handlers

import (
	"bytes"
	"crypto/subtle"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"vertexia-frontend/backend/config"
	"vertexia-frontend/backend/models"
	"vertexia-frontend/backend/renderer"
	"vertexia-frontend/backend/service"
)

const (
	assetUploadDir     = "./uploads/assets"
	fallbackRejectPath = "./static/useful/reject.png"
	fallbackTimePath   = "./static/useful/time.png"
)

var assetTypeExtensions = map[string]map[string]bool{
	models.AssetTypeImage: {".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true},
	models.AssetTypeMesh:  {".glb": true, ".obj": true},
	models.AssetTypeSound: {".mp3": true, ".wav": true, ".ogg": true},
}

var assetSizeLimits = map[string]int64{
	models.AssetTypeImage: 8 << 20,
	models.AssetTypeMesh:  25 << 20,
	models.AssetTypeSound: 15 << 20,
}

const assetMeshMaxTriangles = 16384

func assetContentType(ext string) string {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".glb":
		return "model/gltf-binary"
	case ".obj":
		return "text/plain"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg":
		return "audio/ogg"
	default:
		return "application/octet-stream"
	}
}

func parseAssetID(rawID string) (int, error) {
	clean := strings.TrimSpace(rawID)
	if dotIdx := strings.Index(clean, "."); dotIdx != -1 {
		clean = clean[:dotIdx]
	}
	return strconv.Atoi(clean)
}

func validateAssetContent(assetType, ext string, header []byte) error {
	switch assetType {
	case models.AssetTypeImage:
		valid := bytes.HasPrefix(header, []byte{0xFF, 0xD8}) ||
			bytes.HasPrefix(header, []byte{0x89, 'P', 'N', 'G'}) ||
			bytes.HasPrefix(header, []byte("GIF8")) ||
			len(header) > 11 && bytes.HasPrefix(header, []byte("RIFF")) && string(header[8:12]) == "WEBP"
		if !valid {
			return errors.New("invalid image file")
		}
		if ext == ".png" && !bytes.HasPrefix(header, []byte{0x89, 'P', 'N', 'G'}) {
			return errors.New("invalid PNG file")
		}
		if ext == ".gif" && !bytes.HasPrefix(header, []byte("GIF8")) {
			return errors.New("invalid GIF file")
		}
	case models.AssetTypeMesh:
		if ext == ".glb" && !bytes.HasPrefix(header, []byte("glTF")) {
			return errors.New("invalid GLB file")
		}
	case models.AssetTypeSound:
		valid := bytes.HasPrefix(header, []byte("ID3")) ||
			(len(header) > 1 && header[0] == 0xFF && header[1]&0xE0 == 0xE0) ||
			len(header) > 11 && bytes.HasPrefix(header, []byte("RIFF")) && string(header[8:12]) == "WAVE" ||
			bytes.HasPrefix(header, []byte("OggS"))
		if !valid {
			return errors.New("invalid audio file")
		}
	}
	return nil
}

func wantsAssetJSON(c fiber.Ctx) bool {
	accept := c.Get("Accept")
	if strings.Contains(accept, "application/json") {
		return true
	}
	if c.Get("X-Requested-With") == "XMLHttpRequest" {
		return true
	}
	return c.Get("HX-Request") == "true"
}

func isOwnerOrAdminForAsset(c fiber.Ctx, asset *models.Asset) bool {
	providedUkey := c.Query("ukey")
	if providedUkey == "" {
		providedUkey = c.Query("unikey")
	}
	if providedUkey == "" {
		providedUkey = c.Query("user_key")
	}
	if providedUkey == "" {
		providedUkey = c.Get("X-User-Key")
	}
	if providedUkey == "" {
		providedUkey = c.Get("X-Unikey")
	}
	if providedUkey == "" {
		providedUkey = c.Get("X-Ukey")
	}
	providedUkey = strings.Trim(strings.TrimSpace(providedUkey), "\"")

	if providedUkey != "" && service.User != nil {
		user, err := service.User.GetUserByUnikey(providedUkey)
		if err == nil && user != nil {
			if user.ID == asset.UID || user.HasAdminAccess() {
				return true
			}
		}
	}

	username := GetActiveUser(c)
	if username != "" && service.User != nil {
		user, err := service.User.GetUserByUsername(username)
		if err == nil && user != nil {
			if user.ID == asset.UID || user.HasAdminAccess() {
				return true
			}
		}
	}

	return false
}

func isAuthorizedForAsset(c fiber.Ctx, asset *models.Asset) bool {
	if config.Global != nil {
		expectedServerKey := config.Global.GameserverKey()
		if expectedServerKey != "" {
			providedServerKey := c.Get("X-Gameserver-Key")
			if providedServerKey == "" {
				providedServerKey = c.Get("Gameserver-Key")
			}
			if providedServerKey == "" {
				providedServerKey = c.Get("X-API-Key")
			}
			if providedServerKey == "" {
				providedServerKey = c.Query("gameserver_key")
			}
			if providedServerKey == "" {
				providedServerKey = c.Query("api_key")
			}
			if providedServerKey == "" {
				providedServerKey = c.Query("key")
			}
			if providedServerKey == "" {
				authHeader := c.Get("Authorization")
				if strings.HasPrefix(authHeader, "Bearer ") {
					providedServerKey = strings.TrimPrefix(authHeader, "Bearer ")
				}
			}
			providedServerKey = strings.Trim(strings.TrimSpace(providedServerKey), "\"")
			if providedServerKey != "" && subtle.ConstantTimeCompare([]byte(providedServerKey), []byte(expectedServerKey)) == 1 {
				return true
			}
		}
	}

	providedUkey := c.Query("ukey")
	if providedUkey == "" {
		providedUkey = c.Query("unikey")
	}
	if providedUkey == "" {
		providedUkey = c.Query("user_key")
	}
	if providedUkey == "" {
		providedUkey = c.Get("X-User-Key")
	}
	if providedUkey == "" {
		providedUkey = c.Get("X-Unikey")
	}
	if providedUkey == "" {
		providedUkey = c.Get("X-Ukey")
	}
	providedUkey = strings.Trim(strings.TrimSpace(providedUkey), "\"")

	if providedUkey != "" && service.User != nil {
		user, err := service.User.GetUserByUnikey(providedUkey)
		if err == nil && user != nil {
			if user.ID == asset.UID || user.HasAdminAccess() {
				return true
			}
		}
	}

	username := GetActiveUser(c)
	if username != "" && service.User != nil {
		user, err := service.User.GetUserByUsername(username)
		if err == nil && user != nil {
			if user.ID == asset.UID || user.HasAdminAccess() {
				return true
			}
		}
	}

	return false
}

func AssetsPage(c fiber.Ctx) error {
	username := GetActiveUser(c)
	if username == "" || service.User == nil {
		return c.Redirect().To("/login")
	}
	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		return c.Redirect().To("/login")
	}

	tab := c.Query("tab")
	switch tab {
	case "items", "games", "clans":
	default:
		tab = "assets"
	}

	var assets []*models.Asset
	if service.Asset != nil {
		assets, _ = service.Asset.GetUserAssets(user.ID)
	}
	var items []*models.ShopItem
	if service.Shop != nil {
		items, _ = service.Shop.GetUserItems(user.ID)
	}
	var games []*models.Game
	if service.Game != nil {
		games, _ = service.Game.GetUserGames(user.ID)
	}

	var owned, joined []*models.Clan
	if service.Clan != nil {
		owned, _ = service.Clan.GetOwnedClans(user.ID)
		joined, _ = service.Clan.GetJoinedClans(user.ID)
	}
	ownedIDs := make(map[int]bool, len(owned))
	for _, clan := range owned {
		ownedIDs[clan.ID] = true
	}
	crews := make([]*models.Clan, 0, len(joined))
	for _, clan := range joined {
		if !ownedIDs[clan.ID] {
			crews = append(crews, clan)
		}
	}
	_, notice := takeClanNotice(c)
	return Render(c, "pages/assets", fiber.Map{
		"Title": "My Assets - VERTEXIA", "ActiveTab": tab,
		"Assets": assets, "Items": items, "Games": games,
		"Owned": owned, "Joined": crews, "WornClanID": user.PrimaryClan,
		"Notice": notice,
	}, "layouts/main")
}

func AssetUploadPost(c fiber.Ctx) error {
	jsonResponse := wantsAssetJSON(c)

	username := GetActiveUser(c)
	if username == "" {
		if jsonResponse {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Your session expired. Please log in again, then retry the upload."})
		}
		return c.Redirect().To("/login")
	}

	user, err := service.User.GetUserByUsername(username)
	if err != nil || user == nil {
		if jsonResponse {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Your session expired. Please log in again, then retry the upload."})
		}
		return c.Redirect().To("/login")
	}

	assetType, _ := models.NormalizeAssetType(c.FormValue("type"))

	redirectError := func(msg string) error {
		return c.Redirect().To("/create?type=asset&asset=" + assetType + "&error=" + url.QueryEscape(msg))
	}

	fail := func(msg string, status int) error {
		if jsonResponse {
			return c.Status(status).JSON(fiber.Map{"error": msg})
		}
		return redirectError(msg)
	}

	succeed := func(assetID int) error {
		if jsonResponse {
			return c.JSON(fiber.Map{"success": true, "id": assetID})
		}
		return c.Redirect().To("/create/assets")
	}

	accountAge := time.Since(user.CreationDate)
	if assetType == models.AssetTypeImage {
		if accountAge < 3*24*time.Hour && !user.HasAdminAccess() {
			return fail("Your account must be at least 3 days old to upload image assets", fiber.StatusForbidden)
		}
	} else if assetType == models.AssetTypeMesh || assetType == models.AssetTypeSound {
		if accountAge < 7*24*time.Hour && !user.HasAdminAccess() {
			return fail("Your account must be at least 7 days old to upload "+models.AssetTypeNames[assetType]+" assets", fiber.StatusForbidden)
		}
	}

	extensions, ok := assetTypeExtensions[assetType]
	if !ok {
		return fail("Invalid asset type", fiber.StatusBadRequest)
	}

	fileHeader, err := c.FormFile("file")
	if err != nil {
		return fail("Missing file", fiber.StatusBadRequest)
	}

	ext := strings.ToLower(filepath.Ext(fileHeader.Filename))
	if !extensions[ext] {
		return fail("Invalid file type for "+models.AssetTypeNames[assetType], fiber.StatusBadRequest)
	}

	if fileHeader.Size <= 0 {
		return fail("Empty file", fiber.StatusBadRequest)
	}
	if fileHeader.Size > assetSizeLimits[assetType] {
		return fail("File is too large", fiber.StatusBadRequest)
	}

	src, err := fileHeader.Open()
	if err != nil {
		return fail("Could not read upload", fiber.StatusBadRequest)
	}
	defer src.Close()

	header := make([]byte, 512)
	n, _ := io.ReadFull(src, header)
	header = header[:n]
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return fail("Could not read upload", fiber.StatusBadRequest)
	}

	if err := validateAssetContent(assetType, ext, header); err != nil {
		return fail(err.Error(), fiber.StatusBadRequest)
	}

	fileName, err := models.GenerateRandomString(24)
	if err != nil {
		recordInternalError(c, err)
		return fail("Could not save upload", fiber.StatusInternalServerError)
	}

	dir := filepath.Join(assetUploadDir, strconv.Itoa(user.ID))
	if err := os.MkdirAll(dir, 0755); err != nil {
		recordInternalError(c, err)
		return fail("Could not save upload", fiber.StatusInternalServerError)
	}

	relPath := filepath.Join(strconv.Itoa(user.ID), fileName+ext)
	fullSavedPath := filepath.Join(assetUploadDir, relPath)
	dst, err := os.Create(fullSavedPath)
	if err != nil {
		recordInternalError(c, err)
		return fail("Could not save upload", fiber.StatusInternalServerError)
	}

	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		os.Remove(fullSavedPath)
		recordInternalError(c, err)
		return fail("Could not save upload", fiber.StatusInternalServerError)
	}
	dst.Close()

	var relTexPath string
	if assetType == models.AssetTypeMesh {
		if texHeader, err := c.FormFile("texture"); err == nil && texHeader != nil && texHeader.Size > 0 {
			texExt := strings.ToLower(filepath.Ext(texHeader.Filename))
			if validExtensions := assetTypeExtensions[models.AssetTypeImage]; validExtensions[texExt] {
				if texHeader.Size <= assetSizeLimits[models.AssetTypeImage] {
					if texSrc, err := texHeader.Open(); err == nil {
						texHdr := make([]byte, 512)
						tn, _ := io.ReadFull(texSrc, texHdr)
						texHdr = texHdr[:tn]
						_, _ = texSrc.Seek(0, io.SeekStart)
						if err := validateAssetContent(models.AssetTypeImage, texExt, texHdr); err == nil {
							relTexPath = filepath.Join(strconv.Itoa(user.ID), fileName+"_tex"+texExt)
							fullTexPath := filepath.Join(assetUploadDir, relTexPath)
							if dstTex, err := os.Create(fullTexPath); err == nil {
								_, _ = io.Copy(dstTex, texSrc)
								dstTex.Close()
							}
						}
						texSrc.Close()
					}
				}
			}
		}
	}

	if assetType == models.AssetTypeMesh {
		triangles, err := renderer.MeshTriangleCount(fullSavedPath)
		if err != nil || triangles == 0 {
			os.Remove(fullSavedPath)
			if relTexPath != "" {
				os.Remove(filepath.Join(assetUploadDir, relTexPath))
			}
			return fail("Invalid mesh file", fiber.StatusBadRequest)
		}
		if triangles > assetMeshMaxTriangles {
			os.Remove(fullSavedPath)
			if relTexPath != "" {
				os.Remove(filepath.Join(assetUploadDir, relTexPath))
			}
			return fail("Mesh has too many triangles (max 16384)", fiber.StatusBadRequest)
		}
	}

	if service.Asset == nil {
		os.Remove(fullSavedPath)
		if relTexPath != "" {
			os.Remove(filepath.Join(assetUploadDir, relTexPath))
		}
		return fail("Asset service unavailable", fiber.StatusInternalServerError)
	}

	assetID, err := service.Asset.CreateAsset(user.ID, c.FormValue("name"), c.FormValue("description"), assetType, relPath)
	if err != nil {
		os.Remove(fullSavedPath)
		if relTexPath != "" {
			os.Remove(filepath.Join(assetUploadDir, relTexPath))
		}
		return fail(err.Error(), submissionErrorStatus(err, fiber.StatusBadRequest))
	}

	if assetType == models.AssetTypeMesh {
		meshPath := fullSavedPath
		texPath := ""
		if relTexPath != "" {
			texPath = filepath.Join(assetUploadDir, relTexPath)
		}
		go func() {
			var fullTexPath string
			if texPath != "" {
				fullTexPath = texPath
			}
			if imgBytes, err := renderer.RenderMeshWithTexture(meshPath, fullTexPath); err == nil && len(imgBytes) > 0 {
				cachePath := filepath.Join("static", "renders", "meshes", strconv.Itoa(assetID)+".png")
				_ = os.MkdirAll(filepath.Dir(cachePath), 0755)
				_ = os.WriteFile(cachePath, imgBytes, 0644)
			}
		}()
	}

	return succeed(assetID)
}

func AssetFileGet(c fiber.Ctx) error {
	assetID, err := parseAssetID(c.Params("id"))
	if err != nil || assetID <= 0 {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid asset ID")
	}

	if service.Asset == nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Asset service unavailable")
	}

	asset, err := service.Asset.GetByID(assetID)
	if err != nil || asset == nil {
		return c.Status(fiber.StatusNotFound).SendString("Asset not found")
	}

	if !isAuthorizedForAsset(c, asset) {
		return c.Status(fiber.StatusUnauthorized).SendString("Unauthorized")
	}

	if asset.ApprovalState == models.AssetApprovalRejected {
		c.Set("Content-Type", "image/png")
		c.Set("Cache-Control", "no-cache, no-store, must-revalidate")
		c.Set("X-Asset-Status", models.AssetApprovalRejected)
		c.Set("X-Asset-Fallback", "true")
		return c.SendFile(fallbackRejectPath)
	}

	if asset.ApprovalState != models.AssetApprovalApproved && !isOwnerOrAdminForAsset(c, asset) {
		c.Set("Content-Type", "image/png")
		c.Set("Cache-Control", "no-cache, no-store, must-revalidate")
		c.Set("X-Asset-Status", models.AssetApprovalPending)
		c.Set("X-Asset-Fallback", "true")
		return c.SendFile(fallbackTimePath)
	}

	path := filepath.Join(assetUploadDir, filepath.Clean(asset.FilePath))
	if !strings.HasPrefix(filepath.Clean(path), filepath.Clean(assetUploadDir)+string(os.PathSeparator)) {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid asset path")
	}

	c.Set("Content-Type", assetContentType(filepath.Ext(asset.FilePath)))
	c.Set("Cache-Control", "public, max-age=86400")
	c.Set("X-Asset-Status", asset.ApprovalState)
	return c.SendFile(path)
}

func AssetStatusGet(c fiber.Ctx) error {
	assetID, err := parseAssetID(c.Params("id"))
	if err != nil || assetID <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid asset ID"})
	}

	if service.Asset == nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Asset service unavailable"})
	}

	asset, err := service.Asset.GetByID(assetID)
	if err != nil || asset == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Asset not found"})
	}

	return c.JSON(fiber.Map{
		"id":             asset.ID,
		"type":           asset.Type,
		"approval_state": asset.ApprovalState,
		"uid":            asset.UID,
	})
}

func AssetRenderGet(c fiber.Ctx) error {
	assetID, err := parseAssetID(c.Params("id"))
	if err != nil || assetID <= 0 {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid asset ID")
	}

	if service.Asset == nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Asset service unavailable")
	}

	asset, err := service.Asset.GetByID(assetID)
	if err != nil || asset == nil {
		return c.Status(fiber.StatusNotFound).SendString("Asset not found")
	}

	if !isAuthorizedForAsset(c, asset) {
		return c.Status(fiber.StatusUnauthorized).SendString("Unauthorized")
	}

	if asset.ApprovalState == models.AssetApprovalRejected {
		c.Set("Content-Type", "image/png")
		c.Set("Cache-Control", "no-cache, no-store, must-revalidate")
		c.Set("X-Asset-Status", models.AssetApprovalRejected)
		c.Set("X-Asset-Fallback", "true")
		return c.SendFile(fallbackRejectPath)
	}

	if asset.ApprovalState != models.AssetApprovalApproved && !isOwnerOrAdminForAsset(c, asset) {
		c.Set("Content-Type", "image/png")
		c.Set("Cache-Control", "no-cache, no-store, must-revalidate")
		c.Set("X-Asset-Status", models.AssetApprovalPending)
		c.Set("X-Asset-Fallback", "true")
		return c.SendFile(fallbackTimePath)
	}

	if asset.Type == models.AssetTypeImage {
		return AssetFileGet(c)
	}

	if asset.Type != models.AssetTypeMesh {
		return c.Status(fiber.StatusBadRequest).SendString("Asset is not a mesh")
	}

	cachePath := filepath.Join("static", "renders", "meshes", strconv.Itoa(assetID)+".png")
	if fi, err := os.Stat(cachePath); err == nil && fi.Size() > 0 {
		if imgBytes, err := os.ReadFile(cachePath); err == nil && len(imgBytes) > 0 {
			c.Set("Content-Type", "image/png")
			c.Set("Cache-Control", "public, max-age=86400")
			return c.Send(imgBytes)
		}
	}

	fullPath := filepath.Join(assetUploadDir, filepath.Clean(asset.FilePath))
	if !strings.HasPrefix(filepath.Clean(fullPath), filepath.Clean(assetUploadDir)+string(os.PathSeparator)) {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid asset path")
	}

	var fullTexPath string
	baseWithoutExt := strings.TrimSuffix(fullPath, filepath.Ext(fullPath))
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".webp"} {
		possibleTex := baseWithoutExt + "_tex" + ext
		if _, err := os.Stat(possibleTex); err == nil {
			fullTexPath = possibleTex
			break
		}
	}

	imgBytes, err := renderer.RenderMeshWithTexture(fullPath, fullTexPath)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
	}

	if len(imgBytes) > 0 {
		_ = os.MkdirAll(filepath.Dir(cachePath), 0755)
		tmpPath := cachePath + ".tmp"
		if err := os.WriteFile(tmpPath, imgBytes, 0644); err == nil {
			_ = os.Rename(tmpPath, cachePath)
		} else {
			_ = os.Remove(tmpPath)
		}
	}

	c.Set("Content-Type", "image/png")
	c.Set("Cache-Control", "public, max-age=86400")
	return c.Send(imgBytes)
}

func AdminAssetsAPI(c fiber.Ctx) error {
	_, err := getAdminUser(c)
	if err != nil {
		return adminAPIError(c, err)
	}

	category := c.Query("category")
	page, _ := strconv.Atoi(c.Query("page", "1"))
	limit, _ := strconv.Atoi(c.Query("limit", "12"))

	if service.Asset == nil {
		return c.JSON(fiber.Map{
			"assets":      []*models.Asset{},
			"total":       0,
			"page":        page,
			"limit":       limit,
			"total_pages": 1,
		})
	}

	assets, total, err := service.Asset.GetQueue(category, page, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	totalPages := 1
	if total > 0 {
		totalPages = (total + limit - 1) / limit
	}

	return c.JSON(fiber.Map{
		"assets":      assets,
		"total":       total,
		"page":        page,
		"limit":       limit,
		"total_pages": totalPages,
	})
}

func AdminAssetReviewPost(c fiber.Ctx) error {
	adminUser, err := getAdminUser(c)
	if err != nil {
		return adminAuthError(c, err)
	}

	if !csrfValid(c) {
		return c.Status(fiber.StatusForbidden).SendString("Forbidden")
	}

	assetID, err := strconv.Atoi(c.Params("id"))
	if err != nil || assetID <= 0 {
		return adminModerationError(c, "Invalid asset ID")
	}

	if service.Asset == nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Asset service unavailable")
	}

	asset, err := service.Asset.GetByID(assetID)
	if err != nil || asset == nil {
		return adminModerationError(c, "Asset not found")
	}

	action := c.Params("action")
	state := models.AssetApprovalPending
	actionType := models.ActionApproveAsset
	switch action {
	case "approve":
		state = models.AssetApprovalApproved
		actionType = models.ActionApproveAsset
	case "reject":
		state = models.AssetApprovalRejected
		actionType = models.ActionRejectAsset
	default:
		return adminModerationError(c, "Unknown review action")
	}

	note := strings.TrimSpace(c.FormValue("note"))
	if err := service.Asset.Review(assetID, state, adminUser.ID, note); err != nil {
		return c.Status(submissionErrorStatus(err, fiber.StatusBadRequest)).SendString(err.Error())
	}

	if service.ModHistory != nil {
		_ = service.ModHistory.RecordAssetReview(adminUser, asset.UID, asset.ID, asset.Name, actionType, note)
	}

	if c.Get("Accept") == "application/json" || c.Get("X-Requested-With") == "XMLHttpRequest" || strings.HasPrefix(c.Path(), "/api/") {
		return c.JSON(fiber.Map{
			"success": true,
			"id":      assetID,
			"state":   state,
			"action":  action,
		})
	}

	return adminRedirectAssets(c)
}

func adminRedirectAssets(c fiber.Ctx) error {
	path := "/admin?tab=assets"
	if c.Get("HX-Request") == "true" {
		c.Set("HX-Redirect", path)
		return c.SendStatus(fiber.StatusOK)
	}
	return c.Redirect().To(path)
}
