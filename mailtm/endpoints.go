package mailtm

// DefaultBaseURL 是 mail.tm 公共服务的基础地址。
const DefaultBaseURL = "https://api.mail.tm"

// mail.tm 接口路径（相对基础地址）。
const (
	pathDomains  = "/domains"
	pathAccounts = "/accounts"
	pathToken    = "/token"
	pathMessages = "/messages"
)
