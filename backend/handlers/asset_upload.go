package handlers

import (
	"errors"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/renderer"
)

var assetTextureExtensions = []string{".png", ".jpg", ".jpeg", ".webp", ".gif"}

func assetStoragePath(relative string) (string, error) {
	path := filepath.FromSlash(strings.ReplaceAll(relative, "\\", "/"))
	if !filepath.IsLocal(path) || filepath.Clean(path) == "." {
		return "", errors.New("invalid asset path")
	}
	return filepath.Join(assetUploadDir, path), nil
}

func assetTexturePath(meshPath string) (string, error) {
	base := strings.TrimSuffix(meshPath, filepath.Ext(meshPath))
	for _, ext := range assetTextureExtensions {
		path := base + "_tex" + ext
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() {
			return path, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return "", nil
}

func stageAssetFiles(asset *models.Asset, file, texture *multipart.FileHeader, removeTexture bool) (string, error) {
	if file == nil && asset.FilePath == "" {
		return "", fiber.NewError(fiber.StatusBadRequest, "Missing file")
	}
	if asset.Type != models.AssetTypeMesh && (texture != nil || removeTexture) {
		return "", fiber.NewError(fiber.StatusBadRequest, "Only meshes can have a texture")
	}
	if texture != nil && removeTexture {
		return "", fiber.NewError(fiber.StatusBadRequest, "Choose a replacement texture or remove the current one")
	}

	var oldPath, oldTexture string
	var err error
	if asset.FilePath != "" && (file == nil || (asset.Type == models.AssetTypeMesh && texture == nil && !removeTexture)) {
		oldPath, err = assetStoragePath(asset.FilePath)
		if err != nil {
			return "", err
		}
	}
	if oldPath != "" && asset.Type == models.AssetTypeMesh && texture == nil {
		oldTexture, err = assetTexturePath(oldPath)
		if err != nil {
			return "", err
		}
		if file == nil && removeTexture && oldTexture == "" {
			return "", fiber.NewError(fiber.StatusBadRequest, "There is no texture to remove")
		}
	}

	ownerDir := filepath.Join(assetUploadDir, strconv.Itoa(asset.UID))
	if err := os.MkdirAll(ownerDir, 0755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(ownerDir, "revision-")
	if err != nil {
		return "", err
	}
	base := filepath.Join(dir, "asset")
	var assetPath, texturePath string
	ready := false
	defer func() {
		if !ready {
			if assetPath != "" {
				_ = os.Remove(assetPath)
			}
			if texturePath != "" {
				_ = os.Remove(texturePath)
			}
			_ = os.Remove(dir)
		}
	}()

	if file != nil {
		assetPath, err = writeAssetUpload(file, asset.Type, base)
	} else {
		assetPath = base + filepath.Ext(oldPath)
		err = copyAssetFile(oldPath, assetPath)
		if errors.Is(err, os.ErrNotExist) {
			err = fiber.NewError(fiber.StatusBadRequest, "Choose a replacement asset file")
		}
	}
	if err != nil {
		return "", err
	}
	if asset.Type == models.AssetTypeMesh && file != nil {
		triangles, err := renderer.MeshTriangleCount(assetPath)
		if err != nil || triangles == 0 {
			return "", fiber.NewError(fiber.StatusBadRequest, "Invalid mesh file")
		}
		if triangles > assetMeshMaxTriangles {
			return "", fiber.NewError(fiber.StatusBadRequest, "Mesh has too many triangles (max 16384)")
		}
	}

	switch {
	case texture != nil:
		texturePath, err = writeAssetUpload(texture, models.AssetTypeImage, base+"_tex")
	case oldTexture != "" && !removeTexture:
		texturePath = base + "_tex" + filepath.Ext(oldTexture)
		err = copyAssetFile(oldTexture, texturePath)
	}
	if err != nil {
		return "", err
	}
	ready = true
	return filepath.ToSlash(filepath.Join(strconv.Itoa(asset.UID), filepath.Base(dir), filepath.Base(assetPath))), nil
}

func writeAssetUpload(header *multipart.FileHeader, kind, base string) (string, error) {
	ext := strings.ToLower(filepath.Ext(header.Filename))
	if !assetTypeExtensions[kind][ext] {
		return "", fiber.NewError(fiber.StatusBadRequest, "Invalid file type for "+models.AssetTypeNames[kind])
	}
	if header.Size <= 0 {
		return "", fiber.NewError(fiber.StatusBadRequest, "Empty file")
	}
	if header.Size > assetSizeLimits[kind] {
		return "", fiber.NewError(fiber.StatusBadRequest, "File is too large")
	}

	src, err := header.Open()
	if err != nil {
		return "", fiber.NewError(fiber.StatusBadRequest, "Could not read upload")
	}
	defer src.Close()
	buffer := make([]byte, 512)
	n, err := io.ReadFull(src, buffer)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", fiber.NewError(fiber.StatusBadRequest, "Could not read upload")
	}
	if err := validateAssetContent(kind, ext, buffer[:n]); err != nil {
		return "", fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return "", fiber.NewError(fiber.StatusBadRequest, "Could not read upload")
	}
	path := base + ext
	return path, writeAssetFile(path, src)
}

func copyAssetFile(source, destination string) error {
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	return writeAssetFile(destination, src)
}

func writeAssetFile(path string, src io.Reader) error {
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	return errors.Join(copyErr, dst.Close())
}

func removeAssetRevision(asset *models.Asset) {
	path, err := assetStoragePath(asset.FilePath)
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	if filepath.Dir(dir) != filepath.Join(assetUploadDir, strconv.Itoa(asset.UID)) ||
		!strings.HasPrefix(filepath.Base(dir), "revision-") || strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)) != "asset" {
		return
	}
	_ = os.Remove(path)
	_ = os.Remove(path + ".render.png")
	for _, ext := range assetTextureExtensions {
		_ = os.Remove(filepath.Join(dir, "asset_tex"+ext))
	}
	_ = os.Remove(dir)
}
