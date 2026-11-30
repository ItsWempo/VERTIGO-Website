package service

import (
	"context"
	"regexp"
	"strings"

	"wempotexia-frontend/backend/models"
)

var promoCodePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

func normalizePromoCode(raw string) (string, error) {
	code := strings.TrimSpace(raw)
	if !promoCodePattern.MatchString(code) {
		return "", models.ErrPromoCodeFormat
	}
	return strings.ToUpper(code), nil
}

func (s *ShopService) CreatePromoCode(ctx context.Context, adminID int, promo models.PromoCode) error {
	code, err := normalizePromoCode(promo.Code)
	if err != nil {
		return err
	}
	promo.Code = code
	if promo.ItemID < 0 || promo.Vertices < 0 || promo.Tickets < 0 ||
		(promo.ItemID > 0) == (promo.Vertices > 0 || promo.Tickets > 0) {
		return models.ErrPromoReward
	}
	return s.shopRepo.CreatePromoCode(ctx, adminID, promo)
}

func (s *ShopService) RecentPromoCodes(ctx context.Context) ([]models.PromoCode, error) {
	return s.shopRepo.RecentPromoCodes(ctx)
}

func (s *ShopService) RedeemPromoCode(ctx context.Context, userID int, raw string) (models.PromoCode, error) {
	code, err := normalizePromoCode(raw)
	if err != nil {
		return models.PromoCode{}, models.ErrPromoCodeNotFound
	}
	return s.shopRepo.RedeemPromoCode(ctx, userID, code)
}
