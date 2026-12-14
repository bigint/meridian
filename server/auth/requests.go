package auth

// FirstRunRequest has no String: it carries the setup code and a password.
type FirstRunRequest struct {
	SetupCode    string `json:"setup_code"`
	Name         string `json:"name"`
	EmailAddress string `json:"email_address"`
	Password     string `json:"password"`
}

// UserSettingsRequest: a blank password keeps the current one. No String: it carries passwords.
type UserSettingsRequest struct {
	Name         string `json:"name"`
	EmailAddress string `json:"email_address"`
	Password     string `json:"password"`
	// The password now: checked when the email address or the password changes.
	CurrentPassword string `json:"current_password" ts:"nullable"`
}
