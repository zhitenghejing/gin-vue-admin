package response

type IdentityLogin struct {
	Token              string `json:"token"`
	RefreshToken       string `json:"refreshToken,omitempty"`
	ExpiresAt          int64  `json:"expiresAt"`
	SessionID          string `json:"sessionId"`
	IdleRemainingMS    int64  `json:"idleRemainingMs"`
	SessionRemainingMS int64  `json:"sessionRemainingMs"`
	User               any    `json:"user"`
}

type IdentityOptions struct {
	Enabled    bool   `json:"enabled"`
	AccountURL string `json:"accountUrl"`
	LoginURL   string `json:"loginUrl"`
}
