package models

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

const (
	PowerMember         = 0
	PowerTrainee        = 1
	PowerModerator      = 2
	PowerHeadManager    = 3
	PowerWempotexiaTeam = 4
	PowerOwner          = 5

	PowerAssetCreator = -2
)

type User struct {
	ID                  int
	Username            string
	DisplayName         string
	Mail                string
	Password            string
	Description         string
	Unikey              string
	Power               int
	PrimaryClan         int
	NameColor           string
	CustomCSS           sql.NullString
	Vermail             string
	Vermc               string
	Casom               string
	Bits                int
	Bucks               int
	LastOnline          time.Time
	CreationDate        time.Time
	Views               int
	FeedCaptchas        int
	EmailVerifyToken    sql.NullString
	EmailVerifyExpiry   sql.NullInt64
	Pronouns            string
	Socials             string
	MusicID             sql.NullInt64
	CertifiedCreator    bool
	ContributorBadge    bool
	DisableAutoplay     bool
	ReducedMotion       bool
	DisableBgdim        bool
	HideInventory       bool
	EnableOneko         bool
	BannerEffect        string
	BannerTextBg        bool
	BannerTextBgColor   string
	BannerTextBgBorder  string
	BannerTextBgText    string
	BannerTextBgOpacity int
}

func (u *User) RoleName() string {
	switch {
	case u.Power >= PowerOwner:
		return "owner"
	case u.Power == PowerWempotexiaTeam:
		return "wempotexia-team"
	case u.Power == PowerHeadManager:
		return "head manager"
	case u.Power == PowerModerator:
		return "moderator"
	case u.Power == PowerTrainee:
		return "trainee"
	case u.Power == PowerAssetCreator:
		return "asset-creator"
	default:
		return "member"
	}
}

func (u *User) RoleDisplayName() string {
	return RoleDisplayName(u.Power)
}

func RoleDisplayName(role int) string {
	switch {
	case role >= PowerOwner:
		return "Owner"
	case role == PowerWempotexiaTeam:
		return "WEMPOTEXIA Team"
	case role == PowerHeadManager:
		return "Head Manager"
	case role == PowerModerator:
		return "Moderator"
	case role == PowerTrainee:
		return "Trainee"
	case role == PowerAssetCreator:
		return "Asset creator"
	default:
		return "Member"
	}
}

func (u *User) HasAdminAccess() bool {
	return u.Power >= PowerTrainee
}

func (u *User) HasPower(required int) bool {
	return u.Power >= required
}

func (u *User) HasAssetCreationPrivileges() bool {
	return u.Power == PowerAssetCreator || u.HasAdminAccess()
}

func IsAdminRole(rolePower int) bool {
	return rolePower == PowerAssetCreator || (rolePower >= PowerTrainee && rolePower <= PowerOwner)
}

func CanGrantAdminRole(actorPower, rolePower int) bool {
	return actorPower >= PowerOwner && IsAdminRole(rolePower) && rolePower < actorPower
}

func CanPromoteAdminRole(currentPower, rolePower int) bool {
	if rolePower == PowerAssetCreator {
		return currentPower == PowerMember
	}
	return IsAdminRole(rolePower) && rolePower > currentPower
}

func (u *User) Name() string {
	if strings.TrimSpace(u.DisplayName) != "" {
		return u.DisplayName
	}
	return u.Username
}

func (u *User) IsOnline() bool {
	return !u.LastOnline.IsZero() && time.Since(u.LastOnline) < 5*time.Minute
}

func (u *User) Status() string {
	if u.IsOnline() {
		return "Online"
	}
	return "Offline"
}

func (u *User) LastOnlineLabel() string {
	return LastOnlineLabel(u.LastOnline, time.Now())
}

func (u *User) JoinedLabel() string {
	if u.CreationDate.IsZero() {
		return ""
	}
	return u.CreationDate.Format("Jan 2, 2006")
}

type SocialLink struct {
	Platform string `json:"platform"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	URL      string `json:"url"`
	Icon     string `json:"icon"`
	Color    string `json:"color"`
}

func (u *User) ParsedSocials() []SocialLink {
	if u.Socials == "" {
		return nil
	}
	var raw map[string]string
	if err := json.Unmarshal([]byte(u.Socials), &raw); err != nil {
		return nil
	}

	platforms := []struct {
		Key    string
		Name   string
		Icon   string
		Color  string
		URLFmt func(v string) string
	}{
		{"discord", "Discord", "fa-brands fa-discord", "#5865F2", func(v string) string {
			if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				return v
			}
			return "https://discord.com/users/" + v
		}},
		{"twitter", "Twitter / X", "fa-brands fa-x-twitter", "#000000", func(v string) string {
			if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				return v
			}
			return "https://x.com/" + strings.TrimPrefix(v, "@")
		}},
		{"youtube", "YouTube", "fa-brands fa-youtube", "#FF0000", func(v string) string {
			if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				return v
			}
			if !strings.HasPrefix(v, "@") && !strings.HasPrefix(v, "c/") && !strings.HasPrefix(v, "channel/") {
				return "https://youtube.com/@" + v
			}
			return "https://youtube.com/" + v
		}},
		{"twitch", "Twitch", "fa-brands fa-twitch", "#9146FF", func(v string) string {
			if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				return v
			}
			return "https://twitch.tv/" + v
		}},
		{"github", "GitHub", "fa-brands fa-github", "#24292e", func(v string) string {
			if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				return v
			}
			return "https://github.com/" + v
		}},
		{"instagram", "Instagram", "fa-brands fa-instagram", "#E1306C", func(v string) string {
			if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				return v
			}
			return "https://instagram.com/" + strings.TrimPrefix(v, "@")
		}},
		{"tiktok", "TikTok", "fa-brands fa-tiktok", "#000000", func(v string) string {
			if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				return v
			}
			return "https://tiktok.com/@" + strings.TrimPrefix(v, "@")
		}},
		{"steam", "Steam", "fa-brands fa-steam", "#171a21", func(v string) string {
			if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				return v
			}
			return "https://steamcommunity.com/id/" + v
		}},
	}

	var result []SocialLink
	for _, p := range platforms {
		if val, ok := raw[p.Key]; ok {
			trimmed := strings.TrimSpace(val)
			if trimmed != "" {
				result = append(result, SocialLink{
					Platform: p.Key,
					Name:     p.Name,
					Value:    trimmed,
					URL:      p.URLFmt(trimmed),
					Icon:     p.Icon,
					Color:    p.Color,
				})
			}
		}
	}
	return result
}

type ReplayCache struct {
	mu     sync.RWMutex
	nonces map[string]time.Time
}

func NewReplayCache() *ReplayCache {
	rc := &ReplayCache{
		nonces: make(map[string]time.Time),
	}
	go rc.cleanupLoop()
	return rc
}

func (rc *ReplayCache) Add(nonce string, expiry time.Time) bool {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if _, exists := rc.nonces[nonce]; exists {
		return false
	}
	rc.nonces[nonce] = expiry
	return true
}

func (rc *ReplayCache) cleanupLoop() {
	ticker := time.NewTicker(1 * time.Minute)
	for range ticker.C {
		rc.mu.Lock()
		now := time.Now()
		for nonce, expiry := range rc.nonces {
			if now.After(expiry) {
				delete(rc.nonces, nonce)
			}
		}
		rc.mu.Unlock()
	}
}

func GenerateRandomString(length int) (string, error) {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = charset[int(b[i])%len(charset)]
	}
	return string(b), nil
}
