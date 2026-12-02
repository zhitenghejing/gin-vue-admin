package response

type IdentityLogin struct {
	Token        string `json:"token"`
	RefreshToken string `json:"refreshToken,omitempty"`
	ExpiresAt    int64  `json:"expiresAt"`
	User         any    `json:"user"`
}

type IdentityOptions struct {
	Enabled    bool   `json:"enabled"`
	AccountURL string `json:"accountUrl"`
	LoginURL   string `json:"loginUrl"`
}
