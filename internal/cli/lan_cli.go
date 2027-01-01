package cli

import (
	"errors"
	"os"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/settings"
	fmt "github.com/yetone/magpie/internal/termsafe/termfmt"
)

const lanUsage = `usage: megapie lan [on|off|tunnels [on|off]|localkey [on|off]]
  Gateway › Service › Share on local network, from a terminal.
    megapie lan          whether the gateway is shared, and where it listens
    megapie lan on       other computers on this network reach it, with a gateway key
    megapie lan off      only this computer reaches it: it listens on 127.0.0.1
    megapie lan tunnels on|off
                        Gateway › Service › Answer tunnels on this computer: a Cloudflare Tunnel,
                        Tailscale Funnel or ngrok to the gateway's port is answered with
                        a gateway key while sharing is off; it still listens on 127.0.0.1
    megapie lan localkey on|off
                        Settings › Network and sharing › Local gateway › Require a key
                        on this computer. Every app must send a key. MegaPie gives
                        one to each agent it connects.
  With sharing off, the gateway uses only the port from MAGPIE_ADDR and
  listens on loopback. With sharing on it respects the configured host.
  In Docker, publish as -p 127.0.0.1:3425:3425 to keep it on the host.`

func lanCmd(args []string) error {
	if len(args) > 0 && args[0] == "tunnels" {
		return tunnelsCmd(args[1:])
	}
	if len(args) > 0 && args[0] == "localkey" {
		return localKeyCmd(args[1:])
	}
	if len(args) > 1 {
		return errors.New(lanUsage)
	}
	if len(args) == 1 {
		switch args[0] {
		case "on", "off":
			if err := access.ConfigureLAN(args[0] == "on", false); err != nil {
				return err
			}
		case "status":
		default:
			return fmt.Errorf("unknown %q\n%s", args[0], lanUsage)
		}
	}
	return lanStatus()
}

// tunnelsCmd turns Gateway › Service › Answer tunnels on this computer on or off
// (settings.Tunnels), or says whether it is on.
func tunnelsCmd(args []string) error {
	if len(args) > 1 {
		return errors.New(lanUsage)
	}
	if len(args) == 1 {
		switch args[0] {
		case "on", "off":
			if err := settings.SetTunnels(args[0] == "on"); err != nil {
				return err
			}
		case "status":
		default:
			return fmt.Errorf("unknown %q\n%s", args[0], lanUsage)
		}
	}
	return lanStatus()
}

// localKeyCmd turns Local gateway › Require a key on this computer on or off
// (settings.LocalKey, mrchi110108 on X), setting again every agent magpie
// connected, or says whether it is on.
func localKeyCmd(args []string) error {
	if len(args) > 1 {
		return errors.New(lanUsage)
	}
	if len(args) == 1 {
		switch args[0] {
		case "on", "off":
			rekeyed, err := agent.SetKeyHere(args[0] == "on")
			if err != nil {
				return err
			}
			if err := library.KeyHereChanged(); err != nil {
				rekeyed = errors.Join(rekeyed, err)
			}
			if rekeyed != nil {
				fmt.Fprintf(os.Stderr, "some agents couldn't be given the key: %v; connect them again from MegaPie\n", rekeyed)
			}
		case "status":
		default:
			return fmt.Errorf("unknown %q\n%s", args[0], lanUsage)
		}
	}
	return lanStatus()
}

func lanStatus() error {
	s := settings.Load()
	if s.LAN {
		fmt.Println("Share on local network: on")
	} else {
		fmt.Println("Share on local network: off")
	}
	if s.Tunnels {
		fmt.Println("Answer tunnels on this computer: on (a gateway key is required)")
	} else {
		fmt.Println("Answer tunnels on this computer: off")
	}
	if s.LocalKey {
		fmt.Println("Require a key on this computer: on")
	} else {
		fmt.Println("Require a key on this computer: off")
	}
	if l := addrHeldBack(); l != "" {
		fmt.Println(l)
	}
	if l, ok := gateway.ReadListening(); ok {
		fmt.Printf("the gateway listens on %s (%s, pid %d)\n", l.Addr, l.Serves, l.Pid)
	} else {
		fmt.Println("no MegaPie serves the gateway now")
	}
	return nil
}

// addrHeldBack says that the gateway isn't at the host MAGPIE_ADDR names,
// as Docker's image does (0.0.0.0), while sharing is off; "" when it is.
func addrHeldBack() string {
	env := os.Getenv("MAGPIE_ADDR")
	if env == "" || env == gateway.Addr() || settings.Load().LAN {
		return ""
	}
	return fmt.Sprintf("sharing is off, so MAGPIE_ADDR=%s is restricted to loopback (%s)", env, gateway.Addr())
}
