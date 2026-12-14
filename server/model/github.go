package model

type GitHubStatus struct {
	// Whether Meridian has a GitHub App whose key it can open.
	Connected bool `json:"connected"`
	// The App; null until one is made.
	App *GitHubApp `json:"app"`
	// `MERIDIAN_URL`'s `/hooks/github`.
	WebhookURL string `json:"webhook_url"`
}

type GitHubApp struct {
	Name string `json:"name"`
	// Its page on GitHub.
	HTMLURL string `json:"html_url"`
	// The account that owns it.
	Owner string `json:"owner"`
	// Where an account installs it, picking repositories.
	InstallURL string `json:"install_url"`
}

type GitHubInstallation struct {
	// The user or organization.
	Account string `json:"account"`
	// Its settings page on GitHub, where repositories are picked.
	HTMLURL string `json:"html_url"`
	// Whether it reaches every repository of the account, not picked ones.
	AllRepositories bool `json:"all_repositories"`
}

type GitHubInstallationList struct {
	Installations []GitHubInstallation `json:"installations"`
}

// GitHubAppInput carries the App's private key, a secret: never log it.
type GitHubAppInput struct {
	// The App ID on the App's page on GitHub.
	AppID string `json:"app_id"`
	// The private key GitHub made for the App, as its .pem file holds it.
	PrivateKey string `json:"private_key"`
}

type GitHubRepo struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
}

type GitHubRepoList struct {
	Repos []GitHubRepo `json:"repos"`
}

type GitHubBranchList struct {
	Branches []string `json:"branches"`
}
