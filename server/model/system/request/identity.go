package request

type IdentityBinding struct {
	UserID  uint   `json:"userId" binding:"required"`
	Subject string `json:"subject" binding:"required,max=191"`
}
