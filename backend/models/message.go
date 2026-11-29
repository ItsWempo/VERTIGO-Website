package models

const MessageGroupLimit = 10
const MessageGroupNameLimit = 60

type ChatMessage struct {
	ID         int64  `json:"id"`
	SenderID   int    `json:"senderId"`
	SenderName string `json:"senderName,omitempty"`
	Body       string `json:"body"`
	CreatedAt  int64  `json:"createdAt"`
}

type MessageContact struct {
	ID          int    `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	CanSend     bool   `json:"canSend"`
}

type MessageConversation struct {
	MessageContact
	Latest ChatMessage `json:"latest"`
	Unread bool        `json:"unread"`
}

type MessageInbox struct {
	Contacts      []MessageContact        `json:"contacts"`
	Conversations []MessageConversation   `json:"conversations"`
	Groups        []MessageGroupSummary   `json:"groups"`
	Archived      []ArchivedMessageThread `json:"archived"`
}

type ArchivedMessageThread struct {
	ID        int         `json:"id"`
	Title     string      `json:"title"`
	UpdatedAt int64       `json:"updatedAt"`
	Latest    ChatMessage `json:"latest"`
}

type ArchivedMessageHistory struct {
	Title string `json:"title"`
	MessagePage
}

type MessageHistory struct {
	Contact MessageContact `json:"contact"`
	MessagePage
}

type MessagePage struct {
	Messages []ChatMessage `json:"messages"`
	More     bool          `json:"more"`
}

type MessageGroupSummary struct {
	ID          int64       `json:"id"`
	Name        string      `json:"name"`
	MemberCount int         `json:"memberCount"`
	UpdatedAt   int64       `json:"updatedAt"`
	Latest      ChatMessage `json:"latest"`
	Unread      bool        `json:"unread"`
}

type MessageGroup struct {
	ID      int64            `json:"id"`
	Name    string           `json:"name"`
	Members []MessageContact `json:"members"`
}

type GroupMessageHistory struct {
	Group MessageGroup `json:"group"`
	MessagePage
}
