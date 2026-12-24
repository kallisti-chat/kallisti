package mumbled

// Counts are the people online (an account once, whatever its devices; a
// guest without one per connection) and those of them in a voice channel:
// not text-only, not in a text channel's mirror and not in a lobby.
func (s *Server) Counts() (online, voice int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[uint32]bool{}
	for _, u := range s.state.Users {
		if !u.Registered || !seen[u.UserID] {
			online++
		}
		if u.Registered {
			seen[u.UserID] = true
		}
		if !u.textOnly() && !s.state.mirror(u.Channel) && (u.Channel != 0 || s.state.Has(u, 0, Speak)) {
			voice++
		}
	}
	return online, voice
}
