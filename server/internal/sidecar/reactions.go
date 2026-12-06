package sidecar

import (
	"errors"

	"kallisti.chat/server/internal/emoji"
	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/store"
)

type wireReaction struct {
	Emoji string   `json:"emoji"`
	Users []string `json:"users"`
	IDs   []uint32 `json:"ids"` // Mumble user ids, in the order of Users
}

// Never null in JSON: an event with no reactions left has [].
func toWireReactions(rs []store.Reaction) []wireReaction {
	out := make([]wireReaction, len(rs))
	for i, r := range rs {
		out[i] = wireReaction{Emoji: r.Emoji, Users: r.Users, IDs: r.IDs}
	}
	return out
}

// usableEmoji: an emoji in its normal form, or why it cannot be used: a
// Unicode emoji, the server's (":name:") or a personal one ("<:name:id>").
// add false: one going away (a deleted custom emoji's reactions can still
// be taken back).
func (h *Hub) usableEmoji(e string, add bool) (normal, why string) {
	normal = emoji.Normal(e)
	if _, _, personal := emoji.ParseRef(normal); personal {
		if normal, personal = h.reactionEmoji(normal, add); !personal {
			return "", "no such emoji"
		}
	} else if name, custom := emoji.CustomName(normal); custom && add && !h.hasEmoji(name) {
		return "", "no such emoji on this server"
	} else if !custom && !emoji.Valid(normal) {
		return "", "not an emoji"
	}
	return normal, ""
}

// noReactWithoutWrite refuses a reaction in a chat the user reads but may
// not write in (and that is not a read-only text channel).
const noReactWithoutWrite = "you may not write in this chat, so you cannot react here"

// readOnlyText: the chat is a read-only text channel (see
// Voice.SetReadOnlyChannel), or a thread in one.
func (h *Hub) readOnlyText(c chat) bool {
	c, ok := h.parentOf(c)
	if !ok || c.direct || c.isVoice || h.voice == nil {
		return false
	}
	mirror, ok := h.textMirror(c.id)
	return ok && mirror != 0 && h.voice.ChannelReadOnly(mirror)
}

// react adds or removes the user's reaction. It needs reading the chat,
// and writing as well: everyone in text channels, in voice chats those who
// may write. Read-only text channels are the exception: all their readers
// react, and only posting is for the few. Reactions belong to user ids, so
// only registered users react (web guests have guest accounts). All
// readers get the message's reactions.
func (c *Conn) react(id mumble.Identity, req request) {
	if !id.Registered {
		c.sendError("join with an account (or a guest account) to react")
		return
	}
	normal, why := c.hub.usableEmoji(req.Emoji, req.On)
	if why != "" {
		c.sendError(why)
		return
	}
	m, err := c.hub.store.MessageByID(req.Message)
	if err != nil {
		c.sendError("unknown message")
		return
	}
	ch, ok := c.hub.chatOf(m.ChannelID)
	if !ok || !c.hub.may(id, ch, false) {
		c.sendError("unknown message") // as for messages that do not exist
		return
	}
	if !c.hub.may(id, ch, true) && !c.hub.readOnlyText(ch) {
		c.sendError(noReactWithoutWrite)
		return
	}
	changed, err := c.hub.store.SetReaction(m.ID, normal, id.UserID, id.Name, req.On, c.hub.now())
	if errors.Is(err, store.ErrTooManyReactions) {
		c.sendError("this message has too many different reactions")
		return
	}
	if err != nil {
		c.sendError("cannot store the reaction")
		return
	}
	if !changed {
		return
	}
	if m, err = c.hub.store.MessageByID(m.ID); err != nil {
		return // deleted meanwhile
	}
	c.hub.sendTo(ch, map[string]any{"type": "reactions", "channel": m.ChannelID, "message": m.ID, "reactions": toWireReactions(m.Reactions)})
}
