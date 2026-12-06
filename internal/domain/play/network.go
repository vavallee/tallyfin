package play

// Network is where a viewer is, relative to the server.
type Network string

// The classes of network.
const (
	LAN            Network = "lan"
	WAN            Network = "wan"
	UnknownNetwork Network = "unknown"
)

// Classify says whether address is local by the server's subnets.
func Classify(address string, subnets []string) Network {
	return ""
}
