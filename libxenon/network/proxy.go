package network

// Proxy opens a SOCKS5 proxy on 127.0.0.1 through which apps not written in
// Go reach the network, e.g. http://pixel:8790/. Log in as "tsnet" with the
// password. The system picks the port, so it never clashes.
func (n *Node) Proxy() (addr, password string, err error) {
	addr, password, _, err = n.ts.Loopback()
	return addr, password, err
}
