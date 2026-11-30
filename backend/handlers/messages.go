package handlers

import (
	"encoding/hex"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"
	"wempotexia-frontend/backend/models"
	"wempotexia-frontend/backend/repository"
	"wempotexia-frontend/backend/service"
)

const maxMessageLength = 2000

func MessagesPage(c fiber.Ctx) error {
	c.Set("Cache-Control", "private, no-store")
	if activeUserID(c) == 0 {
		login := "/login?next=" + url.QueryEscape(c.Path())
		if c.Get("HX-Request") == "true" {
			c.Set("HX-Redirect", login)
			return c.SendStatus(fiber.StatusNoContent)
		}
		return c.Redirect().To(login)
	}
	id, group := messageTarget(c, 0)
	archived := c.Params("archiveID") != ""
	if archived {
		id = messageArchiveID(c)
	}
	if id == 0 && (group || archived || c.Params("id") != "") {
		return fiber.ErrNotFound
	}
	return Render(c, "pages/messages", fiber.Map{
		"Title": "Messages - WEMPOTEXIA", "MessagePeer": id, "MessageGroup": group,
		"MessageArchived": archived,
		"MessageLimit":    maxMessageLength, "MessageGroupLimit": models.MessageGroupLimit,
		"MessageGroupNameLimit": models.MessageGroupNameLimit, "MessagesAvailable": service.Messages != nil,
	})
}

func messageArchiveID(c fiber.Ctx) int64 {
	id, err := strconv.ParseInt(c.Params("archiveID"), 10, 32)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func MessageAPIAuth(c fiber.Ctx) error {
	c.Set("Cache-Control", "private, no-store")
	user := activeUserID(c)
	if user == 0 {
		return messageError(c, fiber.StatusUnauthorized, "Log in to view your messages.")
	}
	if service.Messages == nil {
		return messageError(c, fiber.StatusServiceUnavailable, "Messages are unavailable.")
	}
	if c.Method() == fiber.MethodPost {
		if len(c.BodyRaw()) > 64*1024 {
			return messageError(c, fiber.StatusRequestEntityTooLarge, "Message is too long.")
		}
		if !csrfValid(c) {
			return messageError(c, fiber.StatusForbidden, "Refresh the page and try again.")
		}
	}
	c.Locals("messageUser", user)
	return c.Next()
}

func messageError(c fiber.Ctx, status int, message string) error {
	return c.Status(status).JSON(fiber.Map{"error": message})
}

func messageTarget(c fiber.Ctx, user int) (int64, bool) {
	raw := c.Params("groupID")
	group := raw != ""
	if !group {
		raw = c.Params("id")
	}
	bits := 32
	if group {
		bits = 64
	}
	id, err := strconv.ParseInt(raw, 10, bits)
	if err != nil || id <= 0 || (!group && id == int64(user)) {
		return 0, group
	}
	return id, group
}

func messageServerError(c fiber.Ctx, err error) error {
	recordInternalError(c, err)
	return messageError(c, fiber.StatusInternalServerError, "Couldn't load messages. Try again.")
}

func MessageInboxGet(c fiber.Ctx) error {
	user := c.Locals("messageUser").(int)
	inbox, err := service.Messages.Inbox(c.Context(), user)
	if err != nil {
		return messageServerError(c, err)
	}
	return c.JSON(inbox)
}

func MessageArchivedHistoryGet(c fiber.Ctx) error {
	id := messageArchiveID(c)
	if id == 0 {
		return messageError(c, fiber.StatusNotFound, "Conversation unavailable.")
	}
	before, err := strconv.ParseInt(c.Query("before", "0"), 10, 64)
	if err != nil || before < 0 {
		return messageError(c, fiber.StatusBadRequest, "Invalid message history request.")
	}
	history, err := service.Messages.ArchivedHistory(c.Context(), c.Locals("messageUser").(int), id, before)
	if errors.Is(err, repository.ErrMessageContact) {
		return messageError(c, fiber.StatusNotFound, "Conversation unavailable.")
	}
	if err != nil {
		return messageServerError(c, err)
	}
	return c.JSON(history)
}

func MessageHistoryGet(c fiber.Ctx) error {
	user := c.Locals("messageUser").(int)
	target, group := messageTarget(c, user)
	if target == 0 {
		return messageError(c, fiber.StatusNotFound, "Conversation unavailable.")
	}
	before, beforeErr := strconv.ParseInt(c.Query("before", "0"), 10, 64)
	after, afterErr := strconv.ParseInt(c.Query("after", "0"), 10, 64)
	if beforeErr != nil || afterErr != nil || before < 0 || after < 0 || (before > 0 && after > 0) {
		return messageError(c, fiber.StatusBadRequest, "Invalid message history request.")
	}
	var history any
	var err error
	if group {
		history, err = service.Messages.GroupHistory(c.Context(), user, target, before, after)
	} else {
		history, err = service.Messages.History(c.Context(), user, int(target), before, after)
	}
	if errors.Is(err, repository.ErrMessageContact) {
		return messageError(c, fiber.StatusNotFound, "Conversation unavailable.")
	}
	if err != nil {
		return messageServerError(c, err)
	}
	return c.JSON(history)
}

func MessageSendPost(c fiber.Ctx) error {
	user := c.Locals("messageUser").(int)
	target, group := messageTarget(c, user)
	if target == 0 {
		return messageError(c, fiber.StatusNotFound, "Conversation unavailable.")
	}
	body := strings.TrimSpace(c.FormValue("body"))
	if body == "" || !utf8.ValidString(body) || utf8.RuneCountInString(body) > maxMessageLength {
		return messageError(c, fiber.StatusBadRequest, "Messages must be 1 to 2,000 characters.")
	}
	key, err := hex.DecodeString(c.FormValue("key"))
	if err != nil || len(key) != 16 {
		return messageError(c, fiber.StatusBadRequest, "Invalid message. Try again.")
	}
	if err := service.CheckSubmissionText(c.Context(), body); err != nil {
		return messageError(c, submissionErrorStatus(err, fiber.StatusBadRequest), err.Error())
	}
	var recipients []int
	var inserted bool
	path := "/messages/" + strconv.Itoa(user)
	if group {
		recipients, inserted, err = service.Messages.SendGroup(c.Context(), user, target, key, body)
		path = "/messages/groups/" + strconv.FormatInt(target, 10)
	} else {
		inserted, err = service.Messages.Send(c.Context(), user, int(target), key, body)
		recipients = []int{user, int(target)}
	}
	if err != nil {
		if errors.Is(err, repository.ErrMessageRateLimit) {
			c.Set("Retry-After", strconv.FormatInt(int64(repository.MessageSendInterval/time.Second), 10))
			return messageError(c, fiber.StatusTooManyRequests, "Wait a second before sending another message.")
		}
		if errors.Is(err, repository.ErrMessageContact) {
			if group {
				return messageError(c, fiber.StatusNotFound, "Conversation unavailable.")
			}
			return messageError(c, fiber.StatusForbidden, "You can only message friends.")
		}
		recordInternalError(c, err)
		return messageError(c, fiber.StatusInternalServerError, "Couldn't send your message. Try again.")
	}
	if inserted {
		publishNotification("message", user, path, recipients...)
	}
	notifyMessageUsers(recipients...)
	return c.SendStatus(fiber.StatusNoContent)
}

func MessageReadPost(c fiber.Ctx) error {
	user := c.Locals("messageUser").(int)
	target, group := messageTarget(c, user)
	through, err := strconv.ParseInt(c.FormValue("through"), 10, 64)
	if target == 0 || err != nil || through <= 0 {
		return messageError(c, fiber.StatusBadRequest, "Invalid message.")
	}
	var changed bool
	if group {
		changed, err = service.Messages.MarkGroupRead(c.Context(), user, target, through)
	} else {
		changed, err = service.Messages.MarkRead(c.Context(), user, int(target), through)
	}
	if err != nil {
		return messageServerError(c, err)
	}
	if changed {
		notifyMessageUsers(user)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func MessageGroupCreatePost(c fiber.Ctx) error {
	user := c.Locals("messageUser").(int)
	name := strings.TrimSpace(c.FormValue("name"))
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > models.MessageGroupNameLimit ||
		strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return messageError(c, fiber.StatusBadRequest, "Enter a group name of 1 to 60 characters.")
	}
	keys := strings.SplitN(c.FormValue("members"), ",", models.MessageGroupLimit)
	if len(keys) >= models.MessageGroupLimit {
		return messageError(c, fiber.StatusBadRequest, "Groups can have up to 10 people.")
	}
	members := make([]int, 0, len(keys))
	seen := map[int]bool{user: true}
	for _, raw := range keys {
		id, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || id <= 0 || seen[int(id)] {
			return messageError(c, fiber.StatusBadRequest, "Choose up to 9 different friends.")
		}
		seen[int(id)] = true
		members = append(members, int(id))
	}
	key, err := hex.DecodeString(c.FormValue("key"))
	if err != nil || len(key) != 16 {
		return messageError(c, fiber.StatusBadRequest, "Couldn't create the group. Try again.")
	}
	if service.Cooldown != nil {
		if allowed, _ := service.Cooldown.Allow("message-group:"+strconv.Itoa(user), 3*time.Second); !allowed {
			return messageError(c, fiber.StatusTooManyRequests, "Wait a few seconds before creating another group.")
		}
	}
	if err := service.CheckSubmissionText(c.Context(), name); err != nil {
		return messageError(c, submissionErrorStatus(err, fiber.StatusBadRequest), err.Error())
	}
	id, recipients, err := service.Messages.CreateGroup(c.Context(), user, name, members, key)
	if errors.Is(err, repository.ErrMessageContact) {
		return messageError(c, fiber.StatusForbidden, "You can only add friends to a group.")
	}
	if err != nil {
		recordInternalError(c, err)
		return messageError(c, fiber.StatusInternalServerError, "Couldn't create the group. Try again.")
	}
	notifyMessageUsers(recipients...)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func MessageGroupLeavePost(c fiber.Ctx) error {
	user := c.Locals("messageUser").(int)
	target, _ := messageTarget(c, user)
	recipients, err := service.Messages.LeaveGroup(c.Context(), user, target)
	if errors.Is(err, repository.ErrMessageContact) {
		return messageError(c, fiber.StatusNotFound, "Conversation unavailable.")
	}
	if err != nil {
		recordInternalError(c, err)
		return messageError(c, fiber.StatusInternalServerError, "Couldn't leave the group. Try again.")
	}
	notifyMessageUsers(recipients...)
	return c.SendStatus(fiber.StatusNoContent)
}

func SameOriginWebSocket(c fiber.Ctx) bool {
	origin, err := url.Parse(c.Get("Origin"))
	fetchSite := c.Get("Sec-Fetch-Site")
	return err == nil && (origin.Scheme == "https" || origin.Scheme == "http") &&
		strings.EqualFold(origin.Host, c.Host()) && origin.User == nil && origin.RequestURI() == "/" &&
		(fetchSite == "" || fetchSite == "same-origin")
}

func MessageSocketAuth(c fiber.Ctx) error {
	if !websocket.IsWebSocketUpgrade(c) {
		return fiber.ErrUpgradeRequired
	}
	if !SameOriginWebSocket(c) {
		return fiber.ErrForbidden
	}
	user := activeUserID(c)
	if user == 0 {
		return fiber.ErrUnauthorized
	}
	if service.Messages == nil && service.Friend == nil {
		return fiber.ErrServiceUnavailable
	}
	c.Locals("messageUser", user)
	return c.Next()
}

type liveNotification struct {
	Type     string `json:"type"`
	ActorID  int    `json:"actorId"`
	Username string `json:"username"`
	Path     string `json:"path"`
}

type messageSubscription struct {
	updates       chan struct{}
	notifications chan liveNotification
}

var messageSockets = struct {
	sync.Mutex
	users map[int]map[*messageSubscription]struct{}
}{users: make(map[int]map[*messageSubscription]struct{})}

func publishNotification(kind string, actorID int, path string, users ...int) {
	messageSockets.Lock()
	var recipients []*messageSubscription
	for _, user := range users {
		if user <= 0 || user == actorID {
			continue
		}
		for subscriber := range messageSockets.users[user] {
			recipients = append(recipients, subscriber)
		}
	}
	messageSockets.Unlock()
	if len(recipients) == 0 || service.User == nil {
		return
	}
	actor, err := service.User.GetUserByID(actorID)
	if err != nil || actor == nil {
		return
	}
	event := liveNotification{Type: kind, ActorID: actorID, Username: actor.Username, Path: path}
	for _, subscriber := range recipients {
		select {
		case subscriber.notifications <- event:
		default:
		}
	}
}

func notifyMessageUsers(users ...int) {
	messageSockets.Lock()
	defer messageSockets.Unlock()
	for _, user := range users {
		for subscriber := range messageSockets.users[user] {
			select {
			case subscriber.updates <- struct{}{}:
			default:
			}
		}
	}
}

func NotifyDailyRewards() {
	messageSockets.Lock()
	users := make([]int, 0, len(messageSockets.users))
	for user := range messageSockets.users {
		users = append(users, user)
	}
	messageSockets.Unlock()
	notifyMessageUsers(users...)
}

func MessageSocket(conn *websocket.Conn) {
	socket := conn.Conn
	defer socket.Close()
	user := conn.Locals("messageUser").(int)
	subscriber := &messageSubscription{
		updates:       make(chan struct{}, 1),
		notifications: make(chan liveNotification, 32),
	}
	messageSockets.Lock()
	if len(messageSockets.users[user]) >= 12 {
		messageSockets.Unlock()
		return
	}
	if messageSockets.users[user] == nil {
		messageSockets.users[user] = make(map[*messageSubscription]struct{})
	}
	messageSockets.users[user][subscriber] = struct{}{}
	messageSockets.Unlock()
	defer func() {
		messageSockets.Lock()
		delete(messageSockets.users[user], subscriber)
		if len(messageSockets.users[user]) == 0 {
			delete(messageSockets.users, user)
		}
		messageSockets.Unlock()
	}()

	const pongWait = 55 * time.Second
	socket.SetReadLimit(256)
	_ = socket.SetReadDeadline(time.Now().Add(pongWait))
	socket.SetPongHandler(func(string) error {
		return socket.SetReadDeadline(time.Now().Add(pongWait))
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = socket.ReadMessage()
	}()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	select {
	case subscriber.updates <- struct{}{}:
	default:
	}
	for {
		select {
		case <-done:
			return
		case <-ping.C:
			if !service.AccountAccessAllowed(user) ||
				socket.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
		case <-subscriber.updates:
			_ = socket.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if socket.WriteMessage(websocket.TextMessage, []byte("update")) != nil {
				return
			}
		case event := <-subscriber.notifications:
			_ = socket.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if socket.WriteJSON(event) != nil {
				return
			}
		}
	}
}
