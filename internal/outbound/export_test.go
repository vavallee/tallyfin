package outbound

// SetConnect replaces the final TCP connect, after every check has passed.
func SetConnect(c *Client, connect connectFunc) { c.connect = connect }
