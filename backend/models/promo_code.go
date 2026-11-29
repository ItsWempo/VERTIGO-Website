package models

import "errors"

var (
	ErrPromoCodeFormat      = errors.New("Use up to 40 letters, numbers, dashes, or underscores.")
	ErrPromoCodeTaken       = errors.New("That promo code already exists.")
	ErrPromoCodeNotFound    = errors.New("Invalid promo code.")
	ErrPromoCodeRedeemed    = errors.New("You already redeemed this code.")
	ErrPromoItemUnavailable = errors.New("This item is unavailable.")
	ErrPromoItemOwned       = errors.New("You already own this item.")
	ErrPromoReward          = errors.New("Choose either a shop item or a currency reward.")
	ErrPromoBalanceLimit    = errors.New("This reward would exceed your balance limit.")
)

type PromoCode struct {
	Code     string
	ItemID   int
	ItemName string
	Vertices int
	Tickets  int
	Claims   int
}
