package notify

// Emails about a user's own account: their password or email changed, or their role. They have no
// switch: they go whenever email is set, so a change someone else made doesn't go unseen.

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/bigint/meridian/server/auth"
)

// roleName is the role as people read it.
func roleName(role auth.Role) string {
	switch role {
	case auth.RoleOwner:
		return "Owner"
	case auth.RoleAdmin:
		return "Admin"
	case auth.RoleMember:
		return "Member"
	case auth.RoleViewer:
		return "Viewer"
	}
	return role.String()
}

// sendAccount sends in the background: the change is made whether or not the email goes.
func (n *Notifier) sendAccount(to string, subject string, body string) {
	s, v := n.Store, n.Vault
	go func() {
		if _, err := SendEmail(context.Background(), s, v, to, subject, body); err != nil {
			slog.Warn("email an account change", "error", err.Error())
		}
	}()
}

const notYou = "If this wasn't you, ask an Owner or Admin of Meridian to make you a reset link now."

func (n *Notifier) PasswordChanged(to string) {
	body := fmt.Sprintf("The password of your Meridian account at %s was changed, "+
		"and every other session of yours was signed out.\n\n%s\n",
		base(&n.Config.URL), notYou)
	n.sendAccount(to, "Your Meridian password was changed", body)
}

// EmailChanged writes to the old address: the new one belongs to whoever made the change.
func (n *Notifier) EmailChanged(old string, updated string) {
	body := fmt.Sprintf("The email address of your Meridian account at %s was changed from %s to %s. "+
		"Meridian writes to %s from now on.\n\n%s\n",
		base(&n.Config.URL), old, updated, updated, notYou)
	n.sendAccount(old, "Your Meridian email address was changed", body)
}

func (n *Notifier) RoleChanged(to string, by string, from auth.Role, role auth.Role) {
	body := fmt.Sprintf("%s changed your role in Meridian at %s from %s to %s.\n",
		by, base(&n.Config.URL), roleName(from), roleName(role))
	n.sendAccount(to, "Your Meridian role is now "+roleName(role), body)
}
