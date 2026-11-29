package models

import (
	"errors"
	"time"
)

const TradeSlots = 6

var (
	ErrTradeUnavailable = errors.New("Trading is temporarily unavailable.")
	ErrTradeNotFound    = errors.New("Trade not found.")
	ErrTradePrivate     = errors.New("Trading is unavailable between these accounts.")
	ErrTradeTerms       = errors.New("Choose up to six Specials per side and enter whole amounts of Vertices.")
	ErrTradeEmpty       = errors.New("Choose a Special or add Vertices to the offer.")
	ErrTradeCopy        = errors.New("One or more Specials in this offer are no longer available.")
	ErrTradeDuplicate   = errors.New("One side already owns a Special it would receive.")
	ErrTradeFunds       = errors.New("One side does not have enough Vertices for this offer.")
	ErrTradeBalance     = errors.New("This trade would exceed one side's Vertices balance limit.")
	ErrTradeClosed      = errors.New("This offer is no longer open.")
)

type TradeParty struct {
	ID          int
	Username    string
	DisplayName string
	Vertices    int64
}

type TradeItem struct {
	CrateID, ItemID, Serial int
	Name, Type              string
	Version                 int64
}

type TradeTerms struct {
	Give, Receive   []int
	GiveVertices    int64
	ReceiveVertices int64
}

type TradeOffer struct {
	ID, CounterOf, CounterID int64
	Sender, Receiver         TradeParty
	SenderItems              []TradeItem
	ReceiverItems            []TradeItem
	State                    string
	CreatedAt, ExpiresAt     time.Time
}

func (t TradeOffer) StateLabel() string {
	switch t.State {
	case "pending":
		return "Pending"
	case "completed":
		return "Completed"
	case "declined":
		return "Declined"
	case "cancelled":
		return "Cancelled"
	case "countered":
		return "Countered"
	case "expired":
		return "Expired"
	default:
		return "Unavailable"
	}
}
