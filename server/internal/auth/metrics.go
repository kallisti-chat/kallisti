package auth

import "net/http"

// wrongLogin answers a login with a wrong name or password, and counts it.
func (a *Service) wrongLogin(w http.ResponseWriter) {
	a.FailedLogins.Add(1)
	sendError(w, http.StatusUnauthorized, "wrong name or password")
}
