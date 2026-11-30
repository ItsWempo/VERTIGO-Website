package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"wempotexia-frontend/backend/config"
	"wempotexia-frontend/backend/repository"
	filtersvc "wempotexia-frontend/backend/service/filter"
)

var (
	ErrTextBlocked           = errors.New("this text violates the site rules")
	ErrTextCheckUnavailable  = errors.New("the text filter is temporarily unavailable. Please try again later")
	submissionFilterSettings *repository.SubmissionFilterRepository
)

func SubmissionFilterEnabled(ctx context.Context) (bool, error) {
	if submissionFilterSettings == nil {
		return true, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return submissionFilterSettings.Enabled(ctx)
}

func SetSubmissionFilterEnabled(ctx context.Context, enabled bool) error {
	if submissionFilterSettings == nil {
		return errors.New("submission filter settings are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return submissionFilterSettings.SetEnabled(ctx, enabled)
}

func CheckSubmissionText(ctx context.Context, fields ...string) error {
	return checkSubmissionText(ctx, false, fields...)
}

func CheckModerationText(ctx context.Context, fields ...string) error {
	return checkSubmissionText(ctx, true, fields...)
}

func moderateText(fields ...string) error {
	return CheckSubmissionText(context.Background(), fields...)
}

func checkSubmissionText(ctx context.Context, evidence bool, fields ...string) error {
	cfg := config.Global
	if Filter == nil && (cfg == nil || !cfg.FilterEnabled || cfg.TypeSafeAPIKey == "") {
		return nil
	}
	var texts []string
	for _, field := range fields {
		if field = strings.TrimSpace(field); field != "" {
			texts = append(texts, field)
		}
	}
	if len(texts) == 0 {
		return nil
	}
	timeout := 25 * time.Second
	if cfg != nil && cfg.FilterTimeout > 0 {
		timeout = cfg.FilterTimeout + 5*time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	enabled, err := SubmissionFilterEnabled(ctx)
	if err != nil {
		log.Printf("Read submission filter setting: %v", err)
		return ErrTextCheckUnavailable
	}
	if !enabled {
		return nil
	}
	if Filter == nil {
		return ErrTextCheckUnavailable
	}
	check := Filter.Check
	if evidence {
		check = Filter.CheckEvidence
	}
	for _, text := range texts {
		for _, chunk := range submissionTextChunks(text) {
			if chunk = strings.TrimSpace(chunk); chunk == "" {
				continue
			}
			result, err := check(ctx, chunk)
			if err != nil {
				log.Print("Submission text classification failed")
				return ErrTextCheckUnavailable
			}
			if result.Blocked {
				return fmt.Errorf("%w (%s). Edit it and try again", ErrTextBlocked, strings.Join(result.Reasons, ", "))
			}
		}
	}
	return nil
}

func submissionTextChunks(text string) []string {
	if utf8.RuneCountInString(text) <= filtersvc.MaxContentRunes {
		return []string{text}
	}
	const overlap = 128
	runes := []rune(text)
	var chunks []string
	for len(runes) > filtersvc.MaxContentRunes {
		chunks = append(chunks, string(runes[:filtersvc.MaxContentRunes]))
		runes = runes[filtersvc.MaxContentRunes-overlap:]
	}
	return append(chunks, string(runes))
}
