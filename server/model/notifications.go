package model

import "github.com/bigint/meridian/server/notify"

// Notifications is each kind of notification channel, nil until it's set.
type Notifications struct {
	Email *EmailChannel `json:"email"`
}

// EmailChannel is the SMTP server email goes through; the password never comes back.
type EmailChannel struct {
	Host        string  `json:"host"`
	Port        uint16  `json:"port"`
	Username    *string `json:"username"`
	FromAddress string  `json:"from_address"`
	PasswordSet bool    `json:"password_set"`
}

// EmailChannelInput: a blank username signs in as nobody; a blank password keeps the saved one.
// It carries a password, a secret: never log it.
type EmailChannelInput struct {
	Host        string `json:"host"`
	Port        int64  `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	FromAddress string `json:"from_address"`
}

// EmailTestSent is where the test email went: the signed-in user's address.
type EmailTestSent struct {
	To string `json:"to"`
}

// ProjectNotifications is your own switches for a project; `email_set` when Meridian can send email.
type ProjectNotifications struct {
	Switches notify.Switches `json:"switches"`
	EmailSet bool            `json:"email_set"`
}
