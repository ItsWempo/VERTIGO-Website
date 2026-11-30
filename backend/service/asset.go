package service

import (
	"context"
	"errors"
	"strings"

	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/repository"
)

type AssetService struct {
	assetRepo *repository.AssetRepository
}

var ErrAssetReviewChanged = errors.New("The asset changed. Review the current file before deciding.")

func NewAssetService(assetRepo *repository.AssetRepository) *AssetService {
	return &AssetService{assetRepo: assetRepo}
}

func (s *AssetService) CreateAsset(uid int, name, description, assetType, filePath string) (int, error) {
	if s.assetRepo == nil {
		return 0, errors.New("asset service unavailable")
	}
	if uid <= 0 {
		return 0, errors.New("invalid user")
	}

	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if err := ValidateCreationText("asset", name, description); err != nil {
		return 0, err
	}

	normalizedType, _ := models.NormalizeAssetType(assetType)
	if err := moderateText(name, description); err != nil {
		return 0, err
	}
	return s.assetRepo.Create(uid, name, description, normalizedType, filePath)
}

func (s *AssetService) GetUserAssets(uid int) ([]*models.Asset, error) {
	if s.assetRepo == nil {
		return nil, nil
	}
	return s.assetRepo.GetByUserID(uid)
}

func (s *AssetService) GetByID(id int) (*models.Asset, error) {
	if s.assetRepo == nil {
		return nil, errors.New("asset service unavailable")
	}
	if id <= 0 {
		return nil, errors.New("invalid asset ID")
	}
	return s.assetRepo.GetByID(id)
}

func (s *AssetService) UpdateDetails(asset *models.Asset, name, description, replacementPath string) (bool, error) {
	return s.assetRepo.UpdateDetails(asset, name, description, replacementPath)
}

func (s *AssetService) GetQueue(assetType string, page, limit int) ([]*models.Asset, int, error) {
	if s.assetRepo == nil {
		return nil, 0, errors.New("asset service unavailable")
	}
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 12
	}

	filter := ""
	if t := strings.ToLower(strings.TrimSpace(assetType)); t != "" {
		if _, ok := models.AssetTypeNames[t]; ok {
			filter = t
		}
	}

	return s.assetRepo.GetQueue(filter, limit, (page-1)*limit)
}

func (s *AssetService) Review(asset *models.Asset, state string, reviewerID int, note string) error {
	if s.assetRepo == nil {
		return errors.New("asset service unavailable")
	}
	if asset == nil || asset.ID <= 0 {
		return errors.New("invalid asset ID")
	}

	state = models.NormalizeAssetApproval(state)
	if state == models.AssetApprovalPending {
		return errors.New("invalid review state")
	}
	if reviewerID <= 0 {
		return errors.New("invalid reviewer")
	}

	note = strings.TrimSpace(note)
	if len(note) > 500 {
		return errors.New("review note is too long")
	}

	if !asset.IsPending() {
		return ErrAssetReviewChanged
	}

	if err := CheckModerationText(context.Background(), note); err != nil {
		return err
	}
	updated, err := s.assetRepo.UpdateApproval(asset, state, reviewerID, note)
	if err == nil && !updated {
		return ErrAssetReviewChanged
	}
	return err
}
