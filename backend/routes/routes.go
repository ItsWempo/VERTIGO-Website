package routes

import (
	"fmt"
	"log"
	"strings"

	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/gofiber/fiber/v3/middleware/static"
	"wempotexia-frontend/backend/handlers"
	"wempotexia-frontend/backend/config"
)

func Setup(app *fiber.App, termsMarkdown, privacyMarkdown []byte) error {
	termsPage, err := handlers.PolicyPage(termsMarkdown, "/privacy", "Privacy Policy")
	if err != nil {
		return fmt.Errorf("terms of service: %w", err)
	}
	privacyPage, err := handlers.PolicyPage(privacyMarkdown, "/tos", "Terms of Service")
	if err != nil {
		return fmt.Errorf("privacy policy: %w", err)
	}

	app.Use(func(c fiber.Ctx) error {
		if config.Global != nil && config.Global.IsSiteLockActive() && !handlers.IsSiteLockUnlocked(c) {
			path := c.Path()
			if path != "/sitelock" &&
				!strings.HasPrefix(path, "/static") &&
				!strings.HasPrefix(path, "/assets") &&
				path != "/favicon.ico" &&
				!strings.HasPrefix(path, "/api/v1/studio/") &&
				!strings.HasPrefix(path, "/api/v1/gameserver/") &&
				!strings.HasPrefix(path, "/api/v1/asset") &&
				!strings.HasPrefix(path, "/avatar/headshot") &&
				!strings.HasPrefix(path, "/api/v1/avatar/headshot") &&
				path != "/api/v1/auth/validate" {
				if c.Get("HX-Request") == "true" {
					c.Set("HX-Redirect", "/sitelock")
					return c.SendStatus(fiber.StatusFound)
				}
				return c.Redirect().To("/sitelock")
			}
		}
		return c.Next()
	})

	app.Use(func(c fiber.Ctx) error {
		if config.Global != nil && config.Global.IsLiveTimerActive() {
			path := c.Path()
			if path != "/livetimer" &&
				path != "/sitelock" &&
				path != "/api/v1/livetimer" &&
				!strings.HasPrefix(path, "/static") &&
				!strings.HasPrefix(path, "/assets") &&
				path != "/favicon.ico" {
				if c.Get("HX-Request") == "true" {
					c.Set("HX-Redirect", "/livetimer")
					return c.SendStatus(fiber.StatusFound)
				}
				return c.Redirect().To("/livetimer")
			}
		}
		return c.Next()
	})

	app.Get("/livetimer", handlers.LiveTimerGet)
	app.Get("/sitelock", handlers.SiteLockGet)
	app.Post("/sitelock", handlers.AuthAttemptLimiter(), handlers.SiteLockPost)

	app.Use(handlers.EnforceAccountBan)
	app.Get("/banned", handlers.BannedGet)

	app.Use("/ws/feed", func(c fiber.Ctx) error {
		if websocket.IsWebSocketUpgrade(c) {
			if !handlers.SameOriginWebSocket(c) {
				return c.SendStatus(fiber.StatusForbidden)
			}
			username := handlers.GetActiveUser(c)
			if username == "" {
				log.Printf("WS /ws/feed rejected: unauthorized handshake from %s", c.IP())
				return c.SendStatus(fiber.StatusUnauthorized)
			}
			c.Locals("username", username)
			if sess := session.FromContext(c); sess != nil {
				c.Locals("user_id", sess.Get("user_id"))
			}
			return c.Next()
		}
		log.Printf("WS /ws/feed rejected: missing upgrade headers from %s (session_cookie=%t remember_cookie=%t)", c.IP(), c.Cookies("session_id") != "", c.Cookies("wempotexia_remember") != "")
		return fiber.ErrUpgradeRequired
	})
	app.Get("/ws/feed", websocket.New(handlers.FeedWS))
	app.Get("/ws/messages", handlers.MessageSocketAuth, websocket.New(handlers.MessageSocket))

	app.Get("/", handlers.Home)
	app.Get("/home", handlers.Home)
	app.Get("/tos", termsPage)
	app.Get("/privacy", privacyPage)
	app.Get("/login", handlers.LoginGet)
	app.Post("/login", handlers.AuthAttemptLimiter(), handlers.LoginPost)
	app.Get("/register", handlers.RegisterGet)
	app.Post("/register", handlers.AuthAttemptLimiter(), handlers.RegisterPost)
	app.Get("/logout", handlers.Logout)
	app.Get("/altcha", handlers.AltchaLimiter(), handlers.AltchaGet)
	app.Get("/auth/validate", handlers.ValidateUkey)

	app.Get("/studio/auth", handlers.StudioAuthGet)
	app.Post("/studio/auth/allow", handlers.AuthAttemptLimiter(), handlers.StudioAuthAllow)
	app.Post("/studio/auth/deny", handlers.StudioAuthDeny)
	app.Get("/studio/auth/poll", handlers.StudioPollLimiter(), handlers.StudioAuthPoll)

	app.Get("/search", handlers.SearchRedirect)
	app.Get("/api/v1/search", handlers.SearchAPI)

	app.Get("/profile", handlers.ProfileRedirect)
	app.Get("/user/:id", handlers.ProfileGet)
	app.Get("/u/:id", handlers.ProfileGet)
	app.Get("/users", handlers.UsersGet)
	app.Get("/users/cards", handlers.UsersCardsLimiter(), handlers.UsersCardsGet)

	app.Get("/follows", handlers.FollowsGet)
	app.Get("/follows/:id", handlers.FollowsGet)
	app.Get("/friends", handlers.FriendsGet)
	app.Get("/friends/:id", handlers.FriendsGet)
	app.Post("/follow/:id", handlers.SocialActionLimiter(), handlers.FollowUserPost)
	app.Post("/unfollow/:id", handlers.SocialActionLimiter(), handlers.FollowUserPost)
	app.Post("/friends/send/:id", handlers.SocialActionLimiter(), handlers.FriendSendPost)
	app.Post("/friends/accept/:id", handlers.SocialActionLimiter(), handlers.FriendAcceptPost)
	app.Post("/friends/decline/:id", handlers.SocialActionLimiter(), handlers.FriendDeclinePost)
	app.Post("/friends/cancel/:id", handlers.SocialActionLimiter(), handlers.FriendCancelPost)
	app.Post("/friends/remove/:id", handlers.SocialActionLimiter(), handlers.FriendRemovePost)
	app.Get("/messages", handlers.MessagesPage)
	app.Get("/messages/groups/:groupID", handlers.MessagesPage)
	app.Get("/messages/archived/:archiveID", handlers.MessagesPage)
	app.Get("/messages/:id", handlers.MessagesPage)
	app.Get("/trades", handlers.TradesGet)
	app.Get("/trades/index.php", handlers.TradesGet)
	app.Get("/trades/view.php", handlers.LegacyTradeGet)
	app.Get("/trades/send.php", handlers.LegacyTradeSend)
	app.Get("/trades/new/:user", handlers.TradeNew)
	app.Post("/trades/new/:user", handlers.SocialActionLimiter(), handlers.TradeCreate)
	app.Post("/trades/close-all", handlers.SocialActionLimiter(), handlers.TradeCloseAll)
	app.Post("/trades/preferences", handlers.SettingsActionLimiter(), handlers.TradePreferencePost)
	app.Get("/trades/:id/counter", handlers.TradeCounter)
	app.Get("/trades/:id", handlers.TradeGet)
	app.Post("/trades/:id", handlers.SocialActionLimiter(), handlers.TradeRespond)

	app.Get("/forum", handlers.ForumIndexGet)
	app.Get("/forum/mine", handlers.ForumMyThreadsGet)
	app.Get("/forum/s/:id", handlers.ForumBoardGet)
	app.Post("/forum/s/:id/threads", handlers.ClanActionLimiter(), handlers.ForumThreadCreatePost)
	app.Get("/forum/images/:id", handlers.ForumImageGet)
	app.Get("/forum/t/:id", handlers.ForumThreadGet)
	app.Post("/forum/t/:id/replies", handlers.ClanActionLimiter(), handlers.ForumReplyCreatePost)

	app.Get("/clans", handlers.ClansGet)
	app.Get("/clans/:name", handlers.ClanDetailGet)
	app.Post("/clans/:id/join", handlers.ClanActionLimiter(), handlers.ClanJoinPost)
	app.Post("/clans/:id/leave", handlers.ClanActionLimiter(), handlers.ClanLeavePost)
	app.Post("/clans/:id/tag", handlers.ClanActionLimiter(), handlers.ClanTagTogglePost)
	app.Post("/clans/:id/request/cancel", handlers.ClanActionLimiter(), handlers.ClanCancelRequestPost)
	app.Post("/clans/:id/requests/:requestId/approve", handlers.ClanActionLimiter(), handlers.ClanRequestApprovePost)
	app.Post("/clans/:id/requests/:requestId/deny", handlers.ClanActionLimiter(), handlers.ClanRequestDenyPost)
	app.Post("/clans/:id/roles", handlers.ClanActionLimiter(), handlers.ClanRoleCreatePost)
	app.Post("/clans/:id/roles/:roleId", handlers.ClanActionLimiter(), handlers.ClanRoleUpdatePost)
	app.Post("/clans/:id/roles/:roleId/delete", handlers.ClanActionLimiter(), handlers.ClanRoleDeletePost)
	app.Post("/clans/:id/members/:userId/role", handlers.ClanActionLimiter(), handlers.ClanMemberRolePost)
	app.Post("/clans/:id/members/:userId/kick", handlers.ClanActionLimiter(), handlers.ClanMemberKickPost)
	app.Post("/clans/:id/wall", handlers.ClanActionLimiter(), handlers.ClanWallPost)
	app.Post("/clans/:id/wall/:postId/delete", handlers.ClanActionLimiter(), handlers.ClanWallDeletePost)
	app.Post("/clans/:id/wall/:postId/react", handlers.ClanActionLimiter(), handlers.ClanWallReactPost)
	app.Post("/clans/:id/announcements", handlers.ClanActionLimiter(), handlers.ClanAnnouncementCreatePost)
	app.Post("/clans/:id/announcements/:announcementId/delete", handlers.ClanAnnouncementDeletePost)

	app.Get("/settings", handlers.SettingsGet)
	app.Post("/settings/displayname", handlers.SettingsActionLimiter(), handlers.SettingsDisplayNamePost)
	app.Post("/settings/username", handlers.SettingsActionLimiter(), handlers.SettingsUsernamePost)
	app.Post("/settings/password", handlers.AuthAttemptLimiter(), handlers.SettingsPasswordPost)
	app.Post("/settings/bio", handlers.SettingsActionLimiter(), handlers.SettingsBioPost)
	app.Post("/settings/pronouns", handlers.SettingsActionLimiter(), handlers.SettingsPronounsPost)
	app.Post("/settings/socials", handlers.SettingsActionLimiter(), handlers.SettingsSocialsPost)
	app.Post("/settings/music", handlers.SettingsUploadLimiter(), handlers.SettingsMusicPost)
	app.Post("/settings/music/remove", handlers.SettingsActionLimiter(), handlers.SettingsMusicRemovePost)
	app.Post("/settings/banner", handlers.SettingsUploadLimiter(), handlers.SettingsBannerPost)
	app.Post("/settings/banner/remove", handlers.SettingsActionLimiter(), handlers.SettingsBannerRemovePost)
	app.Post("/settings/banner/effect", handlers.SettingsActionLimiter(), handlers.SettingsBannerEffectPost)
	app.Post("/settings/banner/textbg", handlers.SettingsActionLimiter(), handlers.SettingsBannerTextBgPost)
	app.Post("/settings/personalization", handlers.SettingsActionLimiter(), handlers.SettingsPersonalizationPost)
	app.Post("/settings/privacy", handlers.SettingsActionLimiter(), handlers.SettingsPrivacyPost)
	app.Post("/settings/privacy/data", handlers.SettingsActionLimiter(), handlers.AccountDataPost)
	app.Post("/settings/privacy/delete", handlers.AuthAttemptLimiter(), handlers.AccountDeletePost)

	app.Get("/play", handlers.GamesPreviewPage, handlers.PlayGet)
	app.Get("/games", handlers.GamesPreviewPage, handlers.PlayGet)
	app.Get("/play/:id", handlers.GamesPreviewPage, handlers.GameDetailGet)
	app.Post("/play/:id/rate", handlers.RequireGamesAvailable, handlers.GameRatePost)
	app.Post("/play/:id/comments", handlers.RequireGamesAvailable, handlers.ClanActionLimiter(), handlers.GameCommentPost)

	app.Get("/currency", handlers.CurrencyGet)
	app.Post("/currency", handlers.SocialActionLimiter(), handlers.CurrencyPost)
	app.Get("/shop", handlers.ShopGet)
	app.Get("/shop/item/:id", handlers.ShopItemPage)
	app.Post("/shop/purchase/:id", handlers.SocialActionLimiter(), handlers.ShopPurchasePost)
	app.Post("/shop/item/:id/purchase", handlers.SocialActionLimiter(), handlers.ShopPurchasePost)
	app.Post("/shop/item/:id/resale/:serial/:action", handlers.SocialActionLimiter(), handlers.ShopSpecialPost)
	app.Post("/shop/item/:id/comments", handlers.ClanActionLimiter(), handlers.ShopItemCommentPost)
	app.Post("/comments/:id/remove", handlers.ClanActionLimiter(), handlers.CommentRemovePost)
	app.Get("/shop/:id", handlers.ShopItemRedirect)
	app.Get("/item/:id", handlers.ShopItemRedirect)
	app.Get("/redeem", handlers.RedeemGet)
	app.Post("/redeem", handlers.RedeemLimiter(), handlers.RedeemPost)

	app.Get("/avatar", handlers.AvatarEditorPage)
	app.Get("/avatar/:id", handlers.AvatarGet)
	app.Get("/avatar/headshot/:id", handlers.AvatarHeadshotGet)
	app.Get("/avatar/headshots/:id", handlers.AvatarHeadshotGet)
	app.Get("/avatar/shop/:type/:id", handlers.ShopRenderGet)
	app.Get("/avatar/outfit/:id", handlers.AvatarOutfitGet)
	app.Get("/avatar/mesh/:id", handlers.AssetRenderGet)
	app.Post("/avatar/color", handlers.SettingsActionLimiter(), handlers.AvatarUpdateColorsPost)
	app.Post("/avatar/wear", handlers.SettingsActionLimiter(), handlers.AvatarWearItemPost)
	app.Post("/avatar/unwear", handlers.SettingsActionLimiter(), handlers.AvatarUnwearItemPost)
	app.Post("/avatar/outfit/save", handlers.SettingsActionLimiter(), handlers.AvatarSaveOutfitPost)
	app.Post("/avatar/outfit/wear", handlers.SettingsActionLimiter(), handlers.AvatarWearOutfitPost)
	app.Post("/avatar/outfit/delete", handlers.SettingsActionLimiter(), handlers.AvatarDeleteOutfitPost)
	app.Post("/avatar/rerender", handlers.SettingsActionLimiter(), handlers.AvatarReRenderPost)

	app.Get("/create", handlers.CreateGet)
	app.Get("/create/assets", handlers.AssetsPage)
	app.Post("/create/assets", handlers.AssetUploadLimiter(), handlers.AssetUploadPost)
	app.Get("/create/assets/:id/edit", handlers.AssetEdit)
	app.Post("/create/assets/:id/edit", handlers.CreationEditLimiter(), handlers.AssetEdit)
	app.Get("/create/items", func(c fiber.Ctx) error { return c.Redirect().To("/create/assets?tab=items") })
	app.Get("/create/items/:id/edit", handlers.ShopItemEdit)
	app.Post("/create/items/:id/edit", handlers.CreationEditLimiter(), handlers.ShopItemEdit)
	app.Post("/create/shop", handlers.ShopCreateLimiter(), handlers.ShopItemCreatePost)
	app.Get("/create/clans", func(c fiber.Ctx) error { return c.Redirect().To("/create/assets?tab=clans") })
	app.Get("/create/clans/:id/edit", handlers.ClanEditPage)
	app.Post("/create/clan", handlers.ClanCreateLimiter(), handlers.ClanCreatePost)
	app.Post("/create/clans/:id", handlers.ClanUpdateLimiter(), handlers.ClanUpdatePost)
	app.Get("/create/games", func(c fiber.Ctx) error { return c.Redirect().To("/create/assets?tab=games") })
	app.Get("/create/games/:id/edit", handlers.GameEditPage)
	app.Post("/create/game", handlers.GameCreateLimiter(), handlers.GameCreatePost)
	app.Post("/create/games/:id", handlers.GameUpdateLimiter(), handlers.GameUpdatePost)
	app.Post("/create/games/:id/thumbnails/remove", handlers.GameUpdateLimiter(), handlers.GameThumbRemovePost)
	app.Post("/create/games/:id/thumbnails/move", handlers.GameUpdateLimiter(), handlers.GameThumbMovePost)
	app.Get("/assets", func(c fiber.Ctx) error { return c.Redirect().To("/create/assets") })
	app.Post("/assets", handlers.AssetUploadLimiter(), handlers.AssetUploadPost)
	app.Get("/assets/:id/file", handlers.AssetFileGet)
	app.Get("/assets/:id/render", handlers.AssetRenderGet)
	app.Get("/assets/:id/status", handlers.AssetStatusGet)
	app.Get("/assets/:id", handlers.AssetFileGet)
	app.Get("/asset/:id/file", handlers.AssetFileGet)
	app.Get("/asset/:id/status", handlers.AssetStatusGet)
	app.Get("/asset/:id", handlers.AssetFileGet)

	app.Post("/feed", handlers.PostFeed)
	app.Get("/feed/images/:id", handlers.FeedImageGet)
	app.Get("/feed/:id", handlers.FeedSinglePage)
	app.Post("/reports", handlers.SocialActionLimiter(), handlers.ReportPost)

	app.Get("/admin", handlers.AdminIndex)
	app.Get("/admin/content", handlers.AdminContentScrubPage)
	app.Get("/admin/content/image/:id/preview", handlers.AdminContentScrubImageGet)
	app.Get("/admin/content/:kind/:id", handlers.AdminContentScrubPage)
	app.Post("/admin/content/:kind/:id", handlers.AdminContentScrubPost)
	app.Post("/admin", handlers.AdminPromoCodePost)
	app.Get("/admin/reports/:id/images/:image", handlers.AdminReportImageGet)
	app.Post("/admin/reports/:id", handlers.AdminReportPost)
	app.Get("/admin/feed-images/:id", handlers.AdminFeedImageGet)
	app.Post("/admin/feed-images/:id", handlers.AdminFeedImageReviewPost)
	app.Get("/admin/forum-images", handlers.AdminForumImagesGet)
	app.Get("/admin/forum-images/:id", handlers.AdminForumImageGet)
	app.Post("/admin/forum-images/:id", handlers.AdminForumImageReviewPost)
	app.Get("/admin/users/:id", handlers.AdminUserViewPage)
	app.Post("/admin/users/:id/promote", handlers.SettingsActionLimiter(), handlers.AdminPromoteUserPost)
	app.Post("/admin/users/:id/ban", handlers.AdminBanUserPost)
	app.Post("/admin/users/:id/scrub/:action", handlers.AdminScrubPost)
	app.Post("/admin/users/:id/modhist/:mid/retract", handlers.AdminModhistRetractPost)
	app.Post("/admin/users/:id/resetavatar", handlers.AdminResetAvatarPost)
	app.Post("/admin/users/:id/outfits/:oid/delete", handlers.AdminOutfitDeletePost)
	app.Post("/admin/users/:id/badges/:badge", handlers.AdminBadgePost)
	app.Post("/admin/assets/:id/:action", handlers.AdminAssetReviewPost)
	app.Post("/admin/shop/:id/:action", handlers.AdminShopReviewPost)
	app.Post("/admin/banners/:id/:action", handlers.AdminBannerReviewPost)
	app.Post("/admin/clanmedia/:id/:kind/:action", handlers.AdminClanMediaReviewPost)

	api := app.Group("/api/v1")
	api.Get("/navbar-counts", handlers.NavbarCountsGet)
	api.Post("/daily-reward/notice", handlers.DailyRewardNoticePost)
	messages := api.Group("/messages", handlers.MessageAPIAuth)
	messages.Get("/", handlers.MessageInboxGet)
	messages.Post("/groups", handlers.MessageGroupCreatePost)
	messages.Get("/groups/:groupID", handlers.MessageHistoryGet)
	messages.Get("/archived/:archiveID", handlers.MessageArchivedHistoryGet)
	messages.Post("/groups/:groupID", handlers.MessageSendPost)
	messages.Post("/groups/:groupID/read", handlers.MessageReadPost)
	messages.Post("/groups/:groupID/leave", handlers.MessageGroupLeavePost)
	messages.Get("/:id", handlers.MessageHistoryGet)
	messages.Post("/:id", handlers.MessageSendPost)
	messages.Post("/:id/read", handlers.MessageReadPost)

	api.Get("/altcha", handlers.AltchaLimiter(), handlers.AltchaGet)
	api.Get("/auth/validate", handlers.ValidateUkey)
	api.Post("/studio/exchange", handlers.AuthAttemptLimiter(), handlers.StudioAuthExchange)
	api.Get("/studio/exchange", handlers.AuthAttemptLimiter(), handlers.StudioAuthExchange)
	api.Get("/studio/poll", handlers.StudioPollLimiter(), handlers.StudioAuthPoll)
	api.Post("/studio/games", handlers.GameCreateLimiter(), handlers.StudioGameCreatePost)
	api.Get("/studio/games", handlers.StudioGamesListGet)
	api.Post("/studio/games/:id/vrtx", handlers.GameUpdateLimiter(), handlers.StudioGameVrtxUploadPost)
	api.Get("/studio/games/:id/vrtx", handlers.StudioGameVrtxGet)
	api.Get("/studio/games/:id", handlers.StudioGameGet)
	api.Get("/search", handlers.SearchAPI)

	api.Get("/feed", handlers.GetFeedPaginated)
	api.Post("/feed", handlers.PostFeed)
	api.Get("/feed/comments", handlers.GetFeedCommentsHandler)
	api.Get("/comments/:kind/:id", handlers.CommentsAPI)
	api.Get("/feed/:id", handlers.GetFeedSingle)
	api.Get("/images", handlers.SavedImagesGet)
	api.Get("/images/:id", handlers.SavedImageGet)

	api.Get("/user/:id", handlers.ProfileGet)
	api.Get("/u/:id", handlers.ProfileGet)

	api.Get("/friends", handlers.FriendsGet)
	api.Get("/friends/:id", handlers.FriendsGet)
	api.Post("/friends/send/:id", handlers.SocialActionLimiter(), handlers.FriendSendPost)
	api.Post("/friends/accept/:id", handlers.SocialActionLimiter(), handlers.FriendAcceptPost)
	api.Post("/friends/decline/:id", handlers.SocialActionLimiter(), handlers.FriendDeclinePost)
	api.Post("/friends/cancel/:id", handlers.SocialActionLimiter(), handlers.FriendCancelPost)
	api.Post("/friends/remove/:id", handlers.SocialActionLimiter(), handlers.FriendRemovePost)

	api.Get("/settings", handlers.SettingsGet)
	api.Post("/settings/displayname", handlers.SettingsActionLimiter(), handlers.SettingsDisplayNamePost)
	api.Post("/settings/username", handlers.SettingsActionLimiter(), handlers.SettingsUsernamePost)
	api.Post("/settings/password", handlers.AuthAttemptLimiter(), handlers.SettingsPasswordPost)
	api.Post("/settings/bio", handlers.SettingsActionLimiter(), handlers.SettingsBioPost)
	api.Post("/settings/pronouns", handlers.SettingsActionLimiter(), handlers.SettingsPronounsPost)
	api.Post("/settings/socials", handlers.SettingsActionLimiter(), handlers.SettingsSocialsPost)
	api.Post("/settings/music", handlers.SettingsUploadLimiter(), handlers.SettingsMusicPost)
	api.Post("/settings/music/remove", handlers.SettingsActionLimiter(), handlers.SettingsMusicRemovePost)
	api.Post("/settings/banner", handlers.SettingsUploadLimiter(), handlers.SettingsBannerPost)
	api.Post("/settings/banner/remove", handlers.SettingsActionLimiter(), handlers.SettingsBannerRemovePost)
	api.Post("/settings/banner/effect", handlers.SettingsActionLimiter(), handlers.SettingsBannerEffectPost)
	api.Post("/settings/banner/textbg", handlers.SettingsActionLimiter(), handlers.SettingsBannerTextBgPost)
	api.Post("/settings/personalization", handlers.SettingsActionLimiter(), handlers.SettingsPersonalizationPost)
	api.Post("/settings/privacy", handlers.SettingsActionLimiter(), handlers.SettingsPrivacyPost)

	api.Get("/games", handlers.RequireGamesAvailable, handlers.GamesAPI)
	api.Post("/games", handlers.GameCreateLimiter(), handlers.GameCreatePost)
	api.Post("/games/:id", handlers.GameUpdateLimiter(), handlers.GameUpdatePost)
	api.Post("/games/:id/thumbnails/remove", handlers.GameUpdateLimiter(), handlers.GameThumbRemovePost)
	api.Post("/games/:id/thumbnails/move", handlers.GameUpdateLimiter(), handlers.GameThumbMovePost)
	api.Post("/games/:id/rate", handlers.RequireGamesAvailable, handlers.GameRatePost)
	api.Post("/games/:id/join", handlers.RequireGamesAvailable, handlers.GameJoinLimiter(), handlers.GameJoinPost)
	api.Post("/games/:id/join/progress", handlers.RequireGamesAvailable, handlers.GameJoinLimiter(), handlers.GameJoinProgressPost)
	api.Get("/games/:id/servers", handlers.RequireGamesAvailable, handlers.GameServersGet)
	api.Post("/gs/:id/leave", handlers.GameserverLeavePost)

	api.Get("/shop/items", handlers.ShopItemsAPI)
	api.Get("/shop/items/:id", handlers.ShopItemDetailAPI)
	api.Post("/shop/items", handlers.ShopCreateLimiter(), handlers.ShopItemCreatePost)
	api.Post("/shop/purchase/:id", handlers.SocialActionLimiter(), handlers.ShopPurchaseAPI)
	api.Get("/shop/owns/:id", handlers.CrateGetAPI)
	api.Get("/crate/:id", handlers.CrateGetAPI)
	api.Get("/crate", handlers.CrateGetAPI)

	api.Get("/avatar/data/:id", handlers.AvatarDataGet)
	api.Get("/avatar/inventory", handlers.AvatarInventoryAPI)
	api.Get("/avatar/wearing", handlers.AvatarWearingAPI)
	api.Get("/avatar/outfits", handlers.AvatarOutfitsAPI)
	api.Get("/avatar/outfit/:id", handlers.AvatarOutfitGet)
	api.Get("/avatar/:id", handlers.AvatarGet)
	api.Get("/avatar/headshots/:id", handlers.AvatarHeadshotGet)
	api.Get("/avatar/headshot/:id", handlers.AvatarHeadshotGet)
	api.Get("/avatar/shop/:type/:id", handlers.ShopRenderGet)
	api.Get("/avatar/mesh/:id", handlers.AssetRenderGet)
	api.Post("/avatar/color", handlers.SettingsActionLimiter(), handlers.AvatarUpdateColorsPost)
	api.Post("/avatar/wear", handlers.SettingsActionLimiter(), handlers.AvatarWearItemPost)
	api.Post("/avatar/unwear", handlers.SettingsActionLimiter(), handlers.AvatarUnwearItemPost)
	api.Post("/avatar/outfit/save", handlers.SettingsActionLimiter(), handlers.AvatarSaveOutfitPost)
	api.Post("/avatar/outfit/wear", handlers.SettingsActionLimiter(), handlers.AvatarWearOutfitPost)
	api.Post("/avatar/outfit/delete", handlers.SettingsActionLimiter(), handlers.AvatarDeleteOutfitPost)
	api.Post("/avatar/rerender", handlers.SettingsActionLimiter(), handlers.AvatarReRenderPost)

	api.Get("/gameserver/avatar", handlers.GameserverAvatarBundleGet)
	api.Get("/gameserver/avatar/:ukey", handlers.GameserverAvatarBundleGet)
	api.Get("/gameserver/shop/texture/:type/:id", handlers.GameserverShopTextureGet)
	api.Get("/gameserver/shop/mesh/:type/:id", handlers.GameserverShopMeshGet)
	api.Get("/gameserver/games/:id", handlers.GameserverGameGet)
	api.Get("/gameserver/games/:id/vrtx", handlers.GameserverGameVrtxGet)
	api.Get("/gameserver/servers/:id", handlers.GameserverServerGet)
	api.Post("/gameserver/servers/:id/join", handlers.GameserverServerJoinPost)
	api.Post("/gameserver/servers/:id/leave", handlers.GameserverServerLeavePost)
	api.Post("/gameserver/servers/:id/heartbeat", handlers.GameserverServerHeartbeatPost)

	api.Get("/music/search", handlers.ExternalAPILimiter(), handlers.MusicSearchGet)
	api.Get("/music/track/:id", handlers.ExternalAPILimiter(), handlers.MusicTrackGet)
	api.Post("/music/update", handlers.SettingsUploadLimiter(), handlers.SettingsMusicPost)

	api.Post("/create/preview", handlers.CreatePreviewLimiter(), handlers.CreatePreviewPost)
	api.Get("/assets", handlers.AssetsPage)
	api.Post("/assets", handlers.AssetUploadLimiter(), handlers.AssetUploadPost)
	api.Get("/assets/:id/file", handlers.AssetFileGet)
	api.Get("/assets/:id/render", handlers.AssetRenderGet)
	api.Get("/assets/:id/status", handlers.AssetStatusGet)
	api.Get("/assets/:id", handlers.AssetFileGet)
	api.Get("/asset/:id/file", handlers.AssetFileGet)
	api.Get("/asset/:id/status", handlers.AssetStatusGet)
	api.Get("/asset/:id", handlers.AssetFileGet)

	api.Get("/livetimer", handlers.LiveTimerAPIGet)

	api.Post("/admin/filter", handlers.FilterTestAPI)
	api.Post("/admin/filter/settings", handlers.FilterSettingsPost)
	api.Get("/admin/status", handlers.AdminStatusAPI)
	api.Get("/admin/gs", handlers.AdminGSServersAPI)
	api.Get("/admin/gs/health", handlers.AdminGSHealthAPI)
	api.Post("/admin/gs/:id/drain", handlers.AdminGSDrainPost)
	api.Post("/admin/gs/:id/kill", handlers.AdminGSKillPost)
	api.Get("/admin/users", handlers.AdminUsersAPI)
	api.Get("/admin/users/:id", handlers.AdminUserDetailAPI)
	api.Get("/admin/logs", handlers.AdminLogsAPI)
	api.Get("/admin/assets", handlers.AdminAssetsAPI)
	api.Post("/admin/assets/:id/:action", handlers.AdminAssetReviewPost)
	api.Get("/admin/shop", handlers.AdminShopQueueAPI)
	api.Post("/admin/shop/:id/:action", handlers.AdminShopReviewPost)
	api.Get("/admin/banners", handlers.AdminBannerQueueAPI)
	api.Post("/admin/banners/:id/:action", handlers.AdminBannerReviewPost)
	api.Get("/admin/gamemedia", handlers.AdminGameMediaQueueAPI)
	api.Get("/admin/gamemedia/:token/:index", handlers.AdminGameMediaImageGet)
	api.Post("/admin/gamemedia/:token/:action", handlers.AdminGameMediaReviewPost)
	api.Get("/admin/clanmedia", handlers.AdminClanMediaQueueAPI)
	api.Post("/admin/clanmedia/:id/:kind/:action", handlers.AdminClanMediaReviewPost)
	api.Post("/admin/users/:id/scrub/:action", handlers.AdminScrubPost)
	api.Post("/admin/users/:id/modhist/:mid/retract", handlers.AdminModhistRetractPost)
	api.Post("/admin/users/:id/resetavatar", handlers.AdminResetAvatarPost)
	api.Post("/admin/users/:id/outfits/:oid/delete", handlers.AdminOutfitDeletePost)
	api.Post("/admin/users/:id/badges/:badge", handlers.AdminBadgePost)

	app.Get("/static/renders/avatars/full/:id", handlers.AvatarGet)
	app.Get("/static/renders/avatars/headshots/:id", handlers.AvatarHeadshotGet)
	app.Get("/static/renders/outfits/:id", handlers.AvatarOutfitGet)
	app.Get("/static/renders/meshes/:id", handlers.AssetRenderGet)
	app.Get("/static/renders/shop/:type/:id", handlers.ShopRenderGet)

	app.Use(handlers.ModeratedMedia)

	app.Get("/assets*", static.New("./assets", static.Config{
		NotFoundHandler: func(c fiber.Ctx) error {
			return c.Next()
		},
	}))

	app.Get("/static*", static.New("./static", static.Config{
		NotFoundHandler: func(c fiber.Ctx) error {
			return c.Next()
		},
	}))

	app.Get("/*", static.New("./public", static.Config{
		NotFoundHandler: func(c fiber.Ctx) error {
			return c.Next()
		},
	}))

	app.Use(handlers.NotFoundHandler)
	return nil
}
