package handlers

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/renderer"
)

func writeShopImage(header *multipart.FileHeader, kind, destination string) error {
	if header == nil {
		return fiber.NewError(fiber.StatusBadRequest, "Missing "+kind)
	}
	if !shopItemImageExtensions[strings.ToLower(filepath.Ext(header.Filename))] {
		return fiber.NewError(fiber.StatusBadRequest, "Use a PNG or JPEG for the "+kind)
	}
	if header.Size <= 0 || header.Size > shopItemMaxImageBytes {
		return fiber.NewError(fiber.StatusBadRequest, "The "+kind+" must be between 1 byte and 8 MB")
	}
	src, err := header.Open()
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Could not read "+kind)
	}
	defer src.Close()
	if err := saveShopItemImage(src, destination); err != nil {
		if err.Error() == "invalid image file" {
			return fiber.NewError(fiber.StatusBadRequest, "Invalid "+kind)
		}
		return err
	}
	return nil
}

func writeShopModel(header *multipart.FileHeader, destination string) error {
	if header == nil {
		return fiber.NewError(fiber.StatusBadRequest, "Missing 3D model")
	}
	if !strings.EqualFold(filepath.Ext(header.Filename), ".obj") {
		return fiber.NewError(fiber.StatusBadRequest, "Use an OBJ for the 3D model")
	}
	if header.Size <= 0 || header.Size > shopItemMaxModelBytes {
		return fiber.NewError(fiber.StatusBadRequest, "The 3D model must be between 1 byte and 25 MB")
	}
	src, err := header.Open()
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Could not read 3D model")
	}
	defer src.Close()
	dst, err := os.Create(destination)
	if err != nil {
		return err
	}
	size, err := io.Copy(dst, io.LimitReader(src, shopItemMaxModelBytes+1))
	if err := errors.Join(err, dst.Close()); err != nil {
		return err
	}
	if size == 0 || size > shopItemMaxModelBytes {
		return fiber.NewError(fiber.StatusBadRequest, "The 3D model must be between 1 byte and 25 MB")
	}
	triangles, err := renderer.MeshTriangleCount(destination)
	if err != nil || triangles == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid 3D model file")
	}
	if triangles > shopItemMaxModelTriangles {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("3D model has too many triangles (max %d)", shopItemMaxModelTriangles))
	}
	return nil
}

func stageShopFiles(item *models.ShopItem, file, texture *multipart.FileHeader) (string, error) {
	isModel := models.IsShopModel(item.Type)
	if category, _ := models.NormalizeShopCategory(item.Type); category == "all" || (!isModel && texture != nil) {
		return "", fiber.NewError(fiber.StatusBadRequest, "Invalid upload for this item category")
	}
	parent := models.ShopMediaRevisionDir(item.ID, "")
	if err := os.MkdirAll(parent, 0755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parent, "rev-")
	if err != nil {
		return "", err
	}
	revision := filepath.Base(dir)
	ready := false
	defer func() {
		if !ready {
			removeShopMediaRevision(item.ID, revision)
		}
	}()
	imagePath := models.ShopMediaRevisionPath(item.ID, revision, ".png")
	if isModel {
		modelPath := models.ShopMediaRevisionPath(item.ID, revision, ".obj")
		if file == nil {
			err = copyShopMedia(item, ".obj", modelPath, "3D model")
		} else {
			err = writeShopModel(file, modelPath)
		}
		if err != nil {
			return "", err
		}
		if texture == nil {
			err = copyShopMedia(item, ".png", imagePath, "texture")
		} else {
			err = writeShopImage(texture, "texture", imagePath)
		}
	} else {
		err = writeShopImage(file, "image", imagePath)
	}
	if err != nil {
		return "", err
	}
	ready = true
	return revision, nil
}

func creationUploadError(err error) (string, int) {
	var inputErr *fiber.Error
	if errors.As(err, &inputErr) {
		return inputErr.Message, inputErr.Code
	}
	return "Could not save upload", fiber.StatusInternalServerError
}

func copyShopMedia(item *models.ShopItem, extension, destination, kind string) error {
	paths := models.LegacyShopMediaPaths(item.Type, item.ID, extension)
	if item.MediaRevision != "" {
		paths = []string{models.ShopMediaRevisionPath(item.ID, item.MediaRevision, extension)}
	}
	for _, path := range paths {
		err := copyAssetFile(path, destination)
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return fiber.NewError(fiber.StatusBadRequest, "Choose a replacement "+kind)
}

func removeShopMediaRevision(id int, revision string) {
	if revision == "" {
		return
	}
	_ = os.Remove(models.ShopMediaRevisionPath(id, revision, ".png"))
	_ = os.Remove(models.ShopMediaRevisionPath(id, revision, ".obj"))
	_ = os.Remove(models.ShopMediaRevisionPath(id, revision, ".render.png"))
	_ = os.Remove(models.ShopMediaRevisionDir(id, revision))
}
