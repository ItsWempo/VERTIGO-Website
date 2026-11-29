package service

import (
	"context"
	"log"
	"time"
)

const (
	DailyRewardTickets  = 30
	DailyRewardVertices = 15
)

func (s *UserService) DailyRewardNoticePending(ctx context.Context, userID int) (bool, error) {
	return s.userRepo.DailyRewardNoticePending(ctx, userID)
}

func (s *UserService) ClaimDailyRewardNotice(ctx context.Context, userID int) (bits, bucks int, claimed bool, err error) {
	return s.userRepo.ClaimDailyRewardNotice(ctx, userID, DailyRewardTickets, DailyRewardVertices)
}

func (s *UserService) RunDailyRewards(ctx context.Context, onAward func()) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		awarded, err := s.userRepo.AwardDailyRewards(ctx, DailyRewardTickets, DailyRewardVertices)
		if err != nil && ctx.Err() == nil {
			log.Printf("Award daily rewards: %v", err)
		}
		if awarded > 0 && onAward != nil {
			onAward()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
