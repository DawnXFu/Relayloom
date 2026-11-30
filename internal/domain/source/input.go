package source

type ParseState string

const (
	Complete    ParseState = "complete"
	Unsupported ParseState = "unsupported"
	Invalid     ParseState = "error"
	NonNode     ParseState = "non_node"
)

type TLS struct {
	ServerName  string
	Insecure    bool
	ALPN        []string
	Fingerprint string
	Reality     *Reality
}

type Reality struct {
	PublicKey string
	ShortID   string
	SpiderX   string
}

type Transport struct {
	Kind        string
	Path        string
	Host        string
	ServiceName string
}

type Connection struct {
	Protocol   string
	Server     string
	Port       uint16
	Credential string
	Cipher     string
	Flow       string
	TLS        *TLS
	Transport  Transport
	Obfs       string
	ObfsSecret string
	UDP        *bool
	// Anytls keeps its session tuning on the connection so every target can
	// round-trip it. Values are whole seconds; nil means "not specified".
	IdleSessionCheckInterval *int `json:",omitempty"`
	IdleSessionTimeout       *int `json:",omitempty"`
	MinIdleSession           *int `json:",omitempty"`
}

// Raw, Name and Connection can contain secrets. They belong in the workspace's
// sealed payloads and must never be returned directly by a desktop binding.
type Record struct {
	Raw        []byte
	Index      int
	State      ParseState
	Code       string
	Name       string
	Connection *Connection
}

type Input struct {
	Raw     []byte
	Format  string
	Records []Record
	Usable  bool
	Code    string
}
