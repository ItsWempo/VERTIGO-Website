package handlers

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"slices"
	"time"

	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/repository"
	"wempotexia-frontend/backend/service"
	"wempotexia-frontend/backend/service/gsm"
)

const accountErasureDelay = 30 * 24 * time.Hour
const messageErasureDelay = 7 * 24 * time.Hour
const accountErasureInterval = time.Minute

type accountDownload struct {
	*os.File
	removePath string
}

func (d accountDownload) Close() error {
	err := d.File.Close()
	if d.removePath != "" {
		err = errors.Join(err, os.Remove(d.removePath))
	}
	return err
}

func AccountDataPost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return fiber.ErrUnauthorized
	}
	if !csrfValid(c) {
		return fiber.ErrForbidden
	}
	if service.Accounts == nil {
		return fiber.ErrServiceUnavailable
	}

	file, err := os.CreateTemp("", "wempotexia-account-*.zip")
	if err != nil {
		return internalErrorPage(c, err)
	}
	download := accountDownload{File: file}
	if err := os.Remove(file.Name()); err != nil {
		download.removePath = file.Name()
	}
	sent := false
	defer func() {
		if !sent {
			_ = download.Close()
		}
	}()
	archive := zip.NewWriter(file)
	err = service.Accounts.ExportAccount(c.Context(), user.ID, archive, func(files repository.AccountFiles) error {
		return writeAccountFiles(archive, files)
	})
	if errors.Is(err, repository.ErrAccountUnavailable) {
		return fiber.ErrUnauthorized
	}
	if err != nil {
		return internalErrorPage(c, err)
	}
	if err := archive.Close(); err != nil {
		return internalErrorPage(c, err)
	}
	length, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return internalErrorPage(c, err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return internalErrorPage(c, err)
	}
	c.Set("Cache-Control", "private, no-store")
	c.Set("Content-Type", "application/zip")
	c.Set("Content-Disposition", `attachment; filename="wempotexia-data.zip"`)
	if err := c.SendStream(download, int(length)); err != nil {
		return err
	}
	sent = true
	return nil
}

func AccountDeletePost(c fiber.Ctx) error {
	user, err := getSettingsUser(c)
	if err != nil {
		return fiber.ErrUnauthorized
	}
	if !csrfValid(c) {
		return fiber.ErrForbidden
	}
	if service.Accounts == nil {
		return fiber.ErrServiceUnavailable
	}
	if err := service.VerifyPassword(user.Password, c.FormValue("password")); err != nil {
		return c.Redirect().To("/settings?tab=privacy&error=Incorrect+password")
	}
	if err := service.Accounts.CloseAccount(c.Context(), user.ID, user.Password, time.Now()); err != nil {
		return internalErrorPage(c, err)
	}
	feedHubMu.Lock()
	for client, username := range feedClients {
		if username == user.Username {
			_ = client.conn.Close()
			delete(feedClients, client)
		}
	}
	feedHubMu.Unlock()
	if err := removeAccountGameSessions(user.Username, nil); err != nil {
		log.Printf("Remove closed account from game rosters: %v", err)
	}
	return Logout(c)
}

func removeAccountGameSessions(username string, ownedGames map[int]bool) error {
	if service.GSM == nil {
		return nil
	}
	servers, err := service.GSM.ListAll()
	if err != nil {
		return err
	}
	for _, server := range servers {
		if ownedGames[server.GameID] {
			if err := service.GSM.Kill(server.ID); err != nil && !errors.Is(err, gsm.ErrMissing) {
				return err
			}
			continue
		}
		members, err := service.GSM.Store().Members(server.ID)
		if err != nil {
			return err
		}
		confirmed, err := service.GSM.Store().ConfirmedMembers(server.ID)
		if err != nil {
			return err
		}
		if slices.Contains(members, username) || slices.Contains(confirmed, username) {
			if _, err := service.GSM.Leave(server.ID, username); err != nil && !errors.Is(err, gsm.ErrMissing) {
				return err
			}
		}
	}
	return nil
}

func purgeAccountFiles(files repository.AccountFiles) error {
	ownedGames := make(map[int]bool)
	for _, entry := range files.Entries {
		if entry.Kind == "game" {
			ownedGames[entry.ID] = true
		}
	}
	if err := removeAccountGameSessions(files.Username, ownedGames); err != nil {
		return err
	}
	return removeAccountFiles(files)
}

func RunAccountErasure(ctx context.Context) {
	if service.Accounts == nil {
		return
	}
	ticker := time.NewTicker(accountErasureInterval)
	defer ticker.Stop()
	for {
		now := time.Now()
		if err := service.Accounts.EraseClosedAccountMessages(ctx, now.Add(accountErasureInterval-messageErasureDelay)); err != nil {
			log.Printf("Erase messages for closed accounts: %v", err)
		}
		cutoff := now.Add(-accountErasureDelay)
		users, err := service.Accounts.DueAccounts(ctx, cutoff)
		if err != nil {
			log.Printf("Find account closures to process: %v", err)
		}
		for _, userID := range users {
			if err := service.Accounts.PurgeAccount(ctx, userID, cutoff, purgeAccountFiles); err != nil {
				log.Printf("Process account closure: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
