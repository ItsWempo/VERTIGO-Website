package handlers

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"mime/multipart"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/service"
)

const creationEditConflict = "This was edited after you opened it. Review the latest details and try again."

type creationEdit struct {
	Kind, Path, BackPath, ViewPath                     string
	Name, Description, Bucks, Bits                     string
	SavedName, TypeName, ApprovalState, Status         string
	PreviewURL, Revision, Error                        string
	FileAccept, TextureAccept                          string
	FileLabel, TextureLabel                            string
	ReviewNote                                         *string
	CreatedAt                                          time.Time
	ID, NameLimit, DescriptionLimit, BucksMax, BitsMax int
	IsSound, SoundUnavailable, Saved                   bool
	HasTexture, FilesSubmitted                         bool
}

func AssetEdit(c fiber.Ctx) error {
	return editCreation(c, false)
}

func ShopItemEdit(c fiber.Ctx) error {
	return editCreation(c, true)
}

func editCreation(c fiber.Ctx, isItem bool) error {
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id < 1 {
		return serveErrorPage(c, fiber.StatusNotFound)
	}

	page := creationEdit{
		ID: id, Kind: "Asset", Path: fmt.Sprintf("/create/assets/%d/edit", id), BackPath: "/create/assets",
		NameLimit: service.CreationNameLimit, DescriptionLimit: service.CreationDescriptionLimit,
	}
	if isItem {
		page.Kind = "Item"
		page.Path = fmt.Sprintf("/create/items/%d/edit", id)
		page.BackPath += "?tab=items"
		page.ViewPath = fmt.Sprintf("/shop/item/%d", id)
	}

	userID := activeUserID(c)
	if userID == 0 {
		login := "/login?next=" + url.QueryEscape(page.Path)
		if c.Get("HX-Request") == "true" {
			c.Set("HX-Redirect", login)
			return c.SendStatus(fiber.StatusNoContent)
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To(login)
	}

	var asset *models.Asset
	var item *models.ShopItem
	var fileRevision string
	if isItem {
		if service.Shop == nil {
			return serveErrorPage(c, fiber.StatusNotFound)
		}
		item, err = service.Shop.GetCreatorItem(id, userID)
		if err != nil {
			return internalErrorPage(c, err)
		}
		if item == nil {
			return serveErrorPage(c, fiber.StatusNotFound)
		}
		page.Name, page.Description = item.Name, item.Description
		page.Bucks, page.Bits = strconv.Itoa(item.Bucks), strconv.Itoa(item.Bits)
		page.BucksMax = max(item.Bucks, models.MaxShopItemPrice)
		page.BitsMax = max(item.Bits, models.MaxShopItemPrice)
		page.TypeName, page.CreatedAt = item.TypeName, item.CreatedAt
		page.ApprovalState, page.Status = item.ApprovalState, item.ApprovalLabel()
		page.PreviewURL = fmt.Sprintf("/avatar/shop/%s/%d?revision=%s", item.Type, id, item.MediaRevision)
		fileRevision = item.MediaRevision
		if category, _ := models.NormalizeShopCategory(item.Type); category != "all" {
			page.FileAccept, page.FileLabel = "image/png,image/jpeg", "Item Image"
			if models.IsShopModel(category) {
				page.FileAccept, page.FileLabel = ".obj", "3D Model"
				page.TextureAccept, page.TextureLabel = "image/png,image/jpeg", "Model Texture"
			}
		}
	} else {
		if service.Asset == nil {
			return serveErrorPage(c, fiber.StatusNotFound)
		}
		asset, err = service.Asset.GetByID(id)
		if err != nil {
			return internalErrorPage(c, err)
		}
		if asset == nil || asset.UID != userID {
			return serveErrorPage(c, fiber.StatusNotFound)
		}
		page.Name, page.Description = asset.Name, asset.Description
		page.TypeName, page.CreatedAt = asset.TypeName(), asset.CreatedAt
		page.ApprovalState, page.Status, page.ReviewNote = asset.ApprovalState, asset.ApprovalLabel(), asset.ReviewNote
		page.IsSound = asset.Type == models.AssetTypeSound
		page.SoundUnavailable = page.IsSound && asset.ApprovalState == models.AssetApprovalRejected
		page.FileAccept = strings.Join(slices.Sorted(maps.Keys(assetTypeExtensions[asset.Type])), ",")
		page.FileLabel = "Asset File"
		fileRevision = asset.FileRevision()
		preview := "file"
		if asset.Type == models.AssetTypeMesh {
			preview = "render"
			page.TextureAccept = strings.Join(assetTextureExtensions, ",")
			page.TextureLabel = "Mesh Texture"
			if path, err := assetStoragePath(asset.FilePath); err == nil {
				texture, _ := assetTexturePath(path)
				page.HasTexture = texture != ""
			}
		}
		page.PreviewURL = fmt.Sprintf("/api/v1/assets/%d/%s?revision=%s", id, preview, fileRevision)
	}
	page.SavedName = page.Name
	page.Revision = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%q %q %s %s %s", page.Name, page.Description, page.Bucks, page.Bits, fileRevision)))

	if c.Method() != fiber.MethodPost {
		page.FilesSubmitted = c.Query("saved") == "files"
		page.Saved = page.FilesSubmitted || c.Query("saved") == "1"
		return renderCreationEdit(c, page)
	}
	if !csrfValid(c) {
		page.Error = "Refresh the page and try again."
		return renderCreationEdit(c.Status(fiber.StatusForbidden), page)
	}
	if c.FormValue("revision") != page.Revision {
		page.Error = creationEditConflict
		return renderCreationEdit(c.Status(fiber.StatusConflict), page)
	}

	original := page
	page.Name = strings.TrimSpace(c.FormValue("name"))
	page.Description = strings.TrimSpace(c.FormValue("description"))
	fail := func(message string, status int) error {
		page.Error = message
		return renderCreationEdit(c.Status(status), page)
	}

	var bucks, bits int
	if item != nil {
		page.Bucks, page.Bits = c.FormValue("bucks"), c.FormValue("bits")
		bucks, err = parseShopItemPrice(page.Bucks, item.Bucks)
		if err != nil {
			return fail(err.Error(), fiber.StatusBadRequest)
		}
		bits, err = parseShopItemPrice(page.Bits, item.Bits)
		if err != nil {
			return fail(err.Error(), fiber.StatusBadRequest)
		}
	}
	textChanged := page.Name != original.Name || page.Description != original.Description
	if textChanged {
		if err = service.ValidateCreationText(strings.ToLower(page.Kind), page.Name, page.Description); err != nil {
			return fail(err.Error(), fiber.StatusBadRequest)
		}
		if err = service.CheckSubmissionText(c.Context(), page.Name, page.Description); err != nil {
			return fail(err.Error(), submissionErrorStatus(err, fiber.StatusBadRequest))
		}
	}

	replacementPath, shopRevision := "", ""
	if strings.HasPrefix(c.Get(fiber.HeaderContentType), fiber.MIMEMultipartForm) {
		form, err := c.MultipartForm()
		if err != nil {
			return fail("Could not read upload", fiber.StatusBadRequest)
		}
		files, textures := form.File["file"], form.File["texture"]
		if len(files) > 1 || len(textures) > 1 {
			return fail("Choose one file per upload field", fiber.StatusBadRequest)
		}
		var file, texture *multipart.FileHeader
		if len(files) == 1 {
			file = files[0]
		}
		if len(textures) == 1 {
			texture = textures[0]
		}
		removeTexture := c.FormValue("remove_texture") == "1"
		if file != nil || texture != nil || removeTexture {
			switch {
			case asset != nil:
				replacementPath, err = stageAssetFiles(asset, file, texture, removeTexture)
			case removeTexture:
				return fail("Shop items require a texture", fiber.StatusBadRequest)
			default:
				shopRevision, err = stageShopFiles(item, file, texture)
			}
			if err != nil {
				message, status := creationUploadError(err)
				if status == fiber.StatusInternalServerError {
					recordInternalError(c, err)
				}
				return fail(message, status)
			}
		}
	}
	saved := true
	switch {
	case item != nil && (textChanged || bucks != item.Bucks || bits != item.Bits || shopRevision != ""):
		saved, err = service.Shop.UpdateDetails(item, page.Name, page.Description, bucks, bits, shopRevision)
	case asset != nil && (textChanged || replacementPath != ""):
		saved, err = service.Asset.UpdateDetails(asset, page.Name, page.Description, replacementPath)
	}
	if err != nil {
		return internalErrorPage(c, err)
	}
	if !saved {
		if shopRevision != "" {
			removeShopMediaRevision(item.ID, shopRevision)
		}
		if replacementPath != "" {
			removeAssetRevision(&models.Asset{UID: asset.UID, FilePath: replacementPath})
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To(page.Path + "?changed=1")
	}
	if shopRevision != "" {
		removeShopMediaRevision(item.ID, item.MediaRevision)
		return c.Redirect().Status(fiber.StatusSeeOther).To(page.Path + "?saved=files")
	}
	if replacementPath != "" {
		removeAssetRevision(asset)
		return c.Redirect().Status(fiber.StatusSeeOther).To(page.Path + "?saved=files")
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(page.Path + "?saved=1")
}

func renderCreationEdit(c fiber.Ctx, page creationEdit) error {
	if c.Query("changed") == "1" && page.Error == "" && !page.Saved {
		page.Error = creationEditConflict
	}
	return Render(c, "pages/editcreation", fiber.Map{
		"Title":   "Edit " + page.SavedName + " - WEMPOTEXIA",
		"Partial": c.Get("HX-Request") == "true",
		"Edit":    page,
	})
}
