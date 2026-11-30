package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/repository"
	filtersvc "wempotexia-frontend/backend/service/filter"
)

const blockedFixture = "decline this fixture"

func startSubmissionFilterTest(t *testing.T) *atomic.Int32 {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var input struct {
			State struct {
				Content string `json:"content"`
			} `json:"state"`
			Questions map[string]struct {
				Instructions string `json:"instructions"`
			} `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if input.State.Content == "provider outage" {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		harassment := 0
		evidence := strings.Contains(input.Questions["harassment"].Instructions, "quoted or described in good faith")
		if strings.Contains(input.State.Content, blockedFixture) && !evidence {
			harassment = 1
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "test",
			"answers": map[string]map[string]int{
				"profanity":      {"noul": 0},
				"sexual":         {"noul": 0},
				"discrimination": {"noul": 0},
				"harassment":     {"noul": harassment},
				"politics":       {"score": 0},
			},
		})
	}))
	t.Cleanup(server.Close)
	filter, err := filtersvc.Start(filtersvc.Config{
		APIKey: "test-key", BaseURL: server.URL, Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	previousFilter, previousSettings := Filter, submissionFilterSettings
	Filter, submissionFilterSettings = filter, nil
	t.Cleanup(func() {
		Filter, submissionFilterSettings = previousFilter, previousSettings
		_ = filter.Close()
	})
	return &requests
}

func TestSubmissionFilterRejectsBeforeCommentWrite(t *testing.T) {
	requests := startSubmissionFilterTest(t)
	store := &fakeCommentStore{}
	comments := newCommentServiceWithStore(store, nil)
	viewer := &models.User{ID: 1, Username: "alice"}
	target := CommentTarget{Kind: models.CommentTargetShop, ID: 10}

	for _, tc := range []struct {
		body string
		want error
	}{{blockedFixture, ErrTextBlocked}, {"provider outage", ErrTextCheckUnavailable}} {
		if _, err := comments.Post(viewer, target, 0, tc.body); !errors.Is(err, tc.want) {
			t.Fatalf("comment error = %v, want %v", err, tc.want)
		}
	}
	if len(store.rows) != 0 {
		t.Fatal("a rejected comment was written")
	}
	if _, err := comments.Post(viewer, target, 0, "hello world"); err != nil || len(store.rows) != 1 {
		t.Fatalf("allowed comment was not saved: %v", err)
	}

	before := requests.Load()
	if err := CheckSubmissionText(t.Context(), "", " \t "); err != nil || requests.Load() != before {
		t.Fatalf("blank submissions should skip the classifier: %v", err)
	}
}

func TestSubmissionFilterChecksLongTextAndModerationEvidence(t *testing.T) {
	startSubmissionFilterTest(t)
	longText := strings.Repeat("é", filtersvc.MaxContentRunes-5) + blockedFixture
	if err := CheckSubmissionText(t.Context(), "short title", longText); !errors.Is(err, ErrTextBlocked) {
		t.Fatalf("boundary-spanning text was not rejected: %v", err)
	}
	if err := CheckModerationText(t.Context(), blockedFixture); err != nil {
		t.Fatalf("report evidence should use moderation context: %v", err)
	}
}

func TestSubmissionFilterDatabaseSetting(t *testing.T) {
	dsn := os.Getenv("WEMPOTEXIA_SUBMISSION_FILTER_TEST_DSN")
	if dsn == "" {
		t.Skip("set WEMPOTEXIA_SUBMISSION_FILTER_TEST_DSN to an empty disposable MariaDB database")
	}
	requests := startSubmissionFilterTest(t)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	migration, err := os.ReadFile("../database/migrations/012_submission_filter.sql")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, strings.Replace(string(migration), "IF NOT EXISTS ", "", 1)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.ExecContext(context.Background(), "DROP TABLE submission_filter_settings"); err != nil {
			t.Error(err)
		}
	})
	submissionFilterSettings = repository.NewSubmissionFilterRepository(db)
	if enabled, err := SubmissionFilterEnabled(ctx); err != nil || !enabled {
		t.Fatalf("expected filtering enabled by default, got %v, %v", enabled, err)
	}
	if err := SetSubmissionFilterEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	otherConnection, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer otherConnection.Close()
	submissionFilterSettings = repository.NewSubmissionFilterRepository(otherConnection)
	if err := CheckSubmissionText(ctx, blockedFixture); err != nil || requests.Load() != 0 {
		t.Fatalf("persisted disabled setting should skip TypeSafe: %v", err)
	}
	if err := SetSubmissionFilterEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	submissionFilterSettings = repository.NewSubmissionFilterRepository(db)
	if err := CheckSubmissionText(ctx, blockedFixture); !errors.Is(err, ErrTextBlocked) {
		t.Fatalf("persisted enabled setting should reject the text: %v", err)
	}
}
