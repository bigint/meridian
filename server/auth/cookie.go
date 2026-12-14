package auth

import "net/http"

// SessionToken is the session cookie's value, from the first cookie that has its name.
func SessionToken(r *http.Request) (string, bool) {
	c, err := r.Cookie(cookie)
	if err != nil {
		return "", false
	}
	return c.Value, true
}
