package service

import (
	"context"
	"errors"
	"math"
)

const (
	TicketsPerVertex  = 10
	MaxVertexExchange = math.MaxInt32 / TicketsPerVertex
)

var (
	ErrCurrencyAmount      = errors.New("Enter a positive whole amount")
	ErrCurrencyDirection   = errors.New("Choose a currency to exchange")
	ErrTicketMultiple      = errors.New("Enter a multiple of 10 Tickets")
	ErrVertexExchangeLimit = errors.New("Enter a smaller amount of Vertices")
)

func (s *UserService) ExchangeCurrency(ctx context.Context, userID int, from string, amount int64) (int64, error) {
	if amount <= 0 || amount > math.MaxInt32 {
		return 0, ErrCurrencyAmount
	}
	switch from {
	case "vertices":
		if amount > MaxVertexExchange {
			return 0, ErrVertexExchangeLimit
		}
		tickets := amount * TicketsPerVertex
		return tickets, s.userRepo.ExchangeCurrency(ctx, userID, -amount, tickets)
	case "tickets":
		if amount%TicketsPerVertex != 0 {
			return 0, ErrTicketMultiple
		}
		vertices := amount / TicketsPerVertex
		return vertices, s.userRepo.ExchangeCurrency(ctx, userID, vertices, -amount)
	default:
		return 0, ErrCurrencyDirection
	}
}
