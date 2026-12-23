package mumbled

import (
	"errors"
	"html"
	"log/slog"
	"reflect"
	"time"

	"kallisti.chat/server/internal/msgrules"
	"kallisti.chat/server/internal/stafflog"
)

// Message rules (Kallisti, not Mumble): blocked words and link domains,
// and limits for new accounts and guests (see msgrules), saved and changed
// by admins. They apply to Mumble clients' texts here and to web clients'
// messages through CheckMessage. Staff are exempt, but not from word
// replacements (for fun, not moderation).

// MessageRules are the rules (admins only: the lists are for them).
func (s *Server) MessageRules(actor uint32) (msgrules.Rules, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u := s.state.Users[actor]; u == nil || !s.isAdmin(u) {
		return msgrules.Rules{}, errors.New("only admins see the message rules")
	}
	return s.rules, nil
}

// SetMessageRules checks, saves and returns new rules (admins only).
func (s *Server) SetMessageRules(actor uint32, r msgrules.Rules) (msgrules.Rules, error) {
	var line stafflog.Line
	defer line.Write()
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	u := s.state.Users[actor]
	admin := u != nil && s.isAdmin(u)
	by, old := u.identity(), s.rules
	s.mu.Unlock()
	if !admin {
		return msgrules.Rules{}, errors.New("only admins change the message rules")
	}
	r, err := msgrules.Normalize(r)
	if err != nil {
		return msgrules.Rules{}, err
	}
	if s.cfg.DB != nil {
		if err := s.cfg.DB.SetMessageRules(r); err != nil {
			return msgrules.Rules{}, err
		}
	}
	// Compiled before taking mu: it is slow with long lists, and voice
	// waits for mu.
	c := msgrules.Compile(r)
	s.mu.Lock()
	s.rules, s.compiled = r, c
	s.mu.Unlock()
	// The rules as loaded have nil where new ones have empty lists.
	if was, _ := msgrules.Normalize(old); !reflect.DeepEqual(was, r) {
		// How many, never which.
		line.Set(by, "set-message-rules", "server", "new_minutes", r.NewMinutes,
			"words", len(r.Words), "domains", len(r.Domains), "replacements", len(r.Replacements))
	}
	return r, nil
}

// CheckMessage gives the text to post, with the word replacements, or why
// the rules refuse a message of a session. An accepted new message of a
// limited user starts its wait.
func (s *Server) CheckMessage(session uint32, m msgrules.Message) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.userLocked(session)
	if u == nil {
		return "", errors.New("not connected")
	}
	return s.checkMessageLocked(session, u, m)
}

// checkMessageLocked requires s.mu held, releases it while matching, and
// reacquires it before returning, including rejection paths. callers must
// re-read mutable state after the call because it may have changed meanwhile.
func (s *Server) checkMessageLocked(session uint32, u *User, m msgrules.Message) (string, error) {
	c, rules := s.compiled, s.rules
	original := m
	for {
		a := msgrules.Author{Staff: s.state.isStaff(u), Guest: !u.Registered || u.GuestAccount, Since: u.Since}
		checkedAt := s.now()
		s.mu.Unlock()
		m = original
		m.Text = c.Replace(m.Text, func(n int) int {
			// injected pickers need not support concurrent calls.
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.pick(n)
		})
		content := m
		content.Post = false
		err := c.Check(a, content, checkedAt, time.Time{})
		s.mu.Lock()
		next := s.userLocked(session)
		if next == nil || (session&apiSessionBit == 0 && next != u) {
			return "", errors.New("not connected")
		}
		u = next
		current := msgrules.Author{Staff: s.state.isStaff(u), Guest: !u.Registered || u.GuestAccount, Since: u.Since}
		if current != a {
			continue
		}
		now, key := s.now(), timeoutKeyOf(u)
		if err == nil {
			// text was checked above; only the current cooldown remains.
			err = c.Check(a, msgrules.Message{Post: m.Post}, now, s.lastPost[key])
		}
		switch {
		case errors.Is(err, msgrules.ErrWord) || errors.Is(err, msgrules.ErrDomain):
			// For moderators: there is no channel for such notes.
			slog.Info("message refused", "user", u.Name, "registered", u.Registered, "reason", err)
		case err == nil && m.Post && msgrules.Limited(rules, a, now):
			for k, t := range s.lastPost {
				if now.Sub(t) >= msgrules.Interval {
					delete(s.lastPost, k)
				}
			}
			s.lastPost[key] = now
		}
		return m.Text, err
	}
}

// mumbleMessage is a Mumble client's text for the rules: the plain text
// that goes out (tags, and so link targets, do not).
func mumbleMessage(plain string, images bool) msgrules.Message {
	return msgrules.Message{Text: html.UnescapeString(plain), Upload: images, Post: true}
}
