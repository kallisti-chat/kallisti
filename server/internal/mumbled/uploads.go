package mumbled

import (
	"errors"

	"kallisti.chat/server/internal/stafflog"
)

// RandomImageNames reads the image filename policy atomically for every upload.
func (s *Server) RandomImageNames() bool {
	return s.randomImageNames.Load()
}

// SetRandomImageNames saves the image filename policy before publishing it (admins only).
func (s *Server) SetRandomImageNames(actor uint32, enabled bool) (bool, error) {
	var line stafflog.Line
	defer line.Write()
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	u := s.state.Users[actor]
	admin := u != nil && s.isAdmin(u)
	by, old := u.identity(), s.randomImageNames.Load()
	s.mu.Unlock()
	if !admin {
		return false, errors.New("only admins change this setting")
	}
	if s.cfg.DB != nil {
		if err := s.cfg.DB.setSetting("upload_random_image_names", enabled); err != nil {
			return false, err
		}
	}
	s.randomImageNames.Store(enabled)
	if old != enabled {
		line.Set(by, "set-random-image-names", "server", "on", enabled)
	}
	return enabled, nil
}
