package bind

import (
	"encoding/json"
	"net"

	"tailscale.com/net/netmon"
)

// Interfaces lists this device's network interfaces, for systems where Go
// can't read them itself (Android 11 and later).
type Interfaces interface {
	// List returns them as JSON, e.g.
	// [{"name":"wlan0","index":3,"mtu":1500,"up":true,"multicast":true,"addrs":["192.168.1.4/24"]}].
	List() string
}

// UseInterfaces makes Go ask the app for the interface list. Android calls
// it once, before New.
func UseInterfaces(app Interfaces) {
	netmon.RegisterInterfaceGetter(func() ([]netmon.Interface, error) {
		var listed []struct {
			Name         string
			Index        int
			MTU          int
			Up           bool
			Loopback     bool
			PointToPoint bool
			Multicast    bool
			Addrs        []string
		}
		if err := json.Unmarshal([]byte(app.List()), &listed); err != nil {
			return nil, err
		}
		found := make([]netmon.Interface, 0, len(listed))
		for _, l := range listed {
			var flags net.Flags
			if l.Up {
				flags |= net.FlagUp | net.FlagRunning
			}
			if l.Loopback {
				flags |= net.FlagLoopback
			}
			if l.PointToPoint {
				flags |= net.FlagPointToPoint
			}
			if l.Multicast {
				flags |= net.FlagMulticast
			}
			var addrs []net.Addr
			for _, a := range l.Addrs {
				ip, block, err := net.ParseCIDR(a)
				if err != nil {
					return nil, err
				}
				addrs = append(addrs, &net.IPNet{IP: ip, Mask: block.Mask})
			}
			found = append(found, netmon.Interface{
				Interface: &net.Interface{Index: l.Index, MTU: l.MTU, Name: l.Name, Flags: flags},
				AltAddrs:  addrs,
			})
		}
		return found, nil
	})
}
