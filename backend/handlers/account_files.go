package handlers

import (
	"archive/zip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/repository"
	"wempotexia-frontend/backend/service"
)

func accountFilePaths(root *os.Root, files repository.AccountFiles) ([]string, error) {
	paths := []string{service.AvatarFullPath(files.UserID), service.AvatarHeadPath(files.UserID)}
	addDirectory := func(dir string) error {
		err := fs.WalkDir(root.FS(), filepath.ToSlash(dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				paths = append(paths, filepath.FromSlash(path))
			}
			return nil
		})
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := addDirectory(filepath.Join(assetUploadDir, strconv.Itoa(files.UserID))); err != nil {
		return nil, err
	}
	if err := addDirectory(service.AvatarRevisionCacheDir(files.UserID)); err != nil {
		return nil, err
	}
	for _, entry := range files.Entries {
		id := strconv.Itoa(entry.ID)
		switch entry.Kind {
		case "game":
			paths = append(paths, gameIconPath(entry.ID), filepath.Join(gameVrtxUploadDir, id+".vrtx"))
			for index := 1; index <= gameMaxThumbnails; index++ {
				paths = append(paths, gameThumbPath(entry.ID, index))
			}
			dirs, err := fs.ReadDir(root.FS(), filepath.ToSlash(filepath.Clean(gameMediaPendingDir)))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			for _, dir := range dirs {
				gameID, _, ok := parseGameMediaToken(dir.Name())
				if ok && gameID == entry.ID && dir.IsDir() {
					if err := addDirectory(filepath.Join(gameMediaPendingDir, dir.Name())); err != nil {
						return nil, err
					}
				}
			}
		case "shop":
			if err := addDirectory(models.ShopMediaRevisionDir(entry.ID, "")); err != nil {
				return nil, err
			}
			if !filepath.IsLocal(entry.Value) || filepath.Base(entry.Value) != entry.Value {
				continue
			}
			dir := filepath.Join(shopItemUploadDir, entry.Value)
			paths = append(paths, filepath.Join(dir, id+".png"), filepath.Join(dir, id+".obj"),
				filepath.Join("static", "renders", "shop", entry.Value, id+".png"))
		case "outfit":
			paths = append(paths, filepath.Join("static", "renders", "outfits", id+".png"))
			if err := addDirectory(service.OutfitRevisionCacheDir(entry.ID)); err != nil {
				return nil, err
			}
		case "asset":
			paths = append(paths, filepath.Join("static", "renders", "meshes", id+".png"))
		case "banner":
			paths = append(paths, models.BannerImagePath(entry.ID))
		case "clan":
			if name := clanMediaFilePath(entry.Value); name != "" && strings.HasPrefix(filepath.Base(name), id+"_") {
				paths = append(paths, name)
			}
		}
	}
	return paths, nil
}

func removeAccountFiles(files repository.AccountFiles) error {
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	paths, err := accountFilePaths(root, files)
	if err != nil {
		return err
	}
	for _, path := range paths {
		if err := root.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func writeAccountFiles(archive *zip.Writer, files repository.AccountFiles) error {
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	paths, err := accountFilePaths(root, files)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		path = filepath.Clean(path)
		if seen[path] {
			continue
		}
		seen[path] = true
		if err := writeAccountFile(archive, root, path); err != nil {
			return err
		}
	}
	return nil
}

func writeAccountFile(archive *zip.Writer, root *os.Root, path string) error {
	info, err := root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	file, err := root.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()

	path = filepath.ToSlash(path)
	writer, err := archive.Create("files/" + path + ".json")
	if err != nil {
		return err
	}
	name, err := json.Marshal(path)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(writer, `{"path":`+string(name)+`,"encoding":"base64","content":"`); err != nil {
		return err
	}
	encoder := base64.NewEncoder(base64.StdEncoding, writer)
	if _, err := io.Copy(encoder, file); err != nil {
		return err
	}
	if err := encoder.Close(); err != nil {
		return err
	}
	_, err = io.WriteString(writer, "\"}\n")
	return err
}
