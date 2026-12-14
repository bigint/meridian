package proto

// AccessMsg marks request lines: the agent finds them by the literal `"msg":"Request"`, so lines
// are written compact.
const AccessMsg = "Request"

const AccessLevel = "INFO"

// RemoteService is the service logged for a request that went on to another node's proxy, which
// logs it there too.
const RemoteService = "remote"

// AccessLine is one request line the proxy writes.
type AccessLine struct {
	Time  string `json:"time"`
	Level string `json:"level"`
	Msg   string `json:"msg"`
	// RemoteService when it went on to another node's proxy.
	Service string `json:"service"`
	Target  string `json:"target"`
	Host    string `json:"host"`
	Path    string `json:"path"`
	Query   string `json:"query"`
	Method  string `json:"method"`
	Status  uint16 `json:"status"`
	// Nanoseconds.
	Duration          int64  `json:"duration"`
	RemoteAddr        string `json:"remote_addr"`
	ClientIP          string `json:"client_ip"`
	Country           string `json:"country"`
	ReqContentLength  int64  `json:"req_content_length"`
	RespContentLength int64  `json:"resp_content_length"`
	UserAgent         string `json:"user_agent"`
	Proto             string `json:"proto"`
	CfRay             string `json:"cf_ray"`
	Trace             string `json:"trace"`
}
