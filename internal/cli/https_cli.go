package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/certstore"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/settings"
	fmt "github.com/yetone/magpie/internal/termsafe/termfmt"
)

const httpsUsage = `usage: megapie https [on|off|trust|untrust|import <cert.pem> [<key.pem>…]|remove|ca [--out <folder>]]
  MegaPie's gateway, and megapie web's page, answer at https:// too: apps on this
  computer at https://localhost:<port>, other computers at this computer's address
  (zhangly1 and eachg0 on X). This computer may still call plain http://.
    megapie https              whether it is on, the addresses, the certificate served
                              and MegaPie's CA
    megapie https on|off       require HTTPS for remote devices or serve HTTP
    megapie https trust        have this computer trust https://localhost: makes MegaPie's
                              local CA (it signs only for localhost, this computer's name
                              and private addresses) and adds it to the system's trusted
                              certificates, behind the system's own prompt: the login
                              keychain on macOS, the user's Root store on Windows, the
                              system's anchors on Linux.
    megapie https untrust      take it back out, and delete the local CA and its key
    megapie https import <files>  serve your own certificate (its chain after it) and key,
                              PEM, in one file or several; kept in MegaPie's folder
    megapie https remove       back to a certificate MegaPie's own CA signs for this
                              computer's names and addresses
    megapie https ca           save MegaPie's CA as megapie-ca.crt in Downloads (or --out)
  Without a certificate of your own, each computer that calls MegaPie trusts its CA once.
  Export the CA from Settings or with megapie https ca.`

func httpsCmd(args []string) error {
	if len(args) == 0 || args[0] == "status" {
		return httpsStatus()
	}
	switch args[0] {
	case "on", "off":
		on := args[0] != "off"
		if on {
			if c, _ := gateway.ImportedFiles(); c == "" {
				if _, _, err := gateway.CA(); err != nil {
					return err
				}
			}
		}
		if err := settings.SetHTTPS(on); err != nil {
			return err
		}
		if !on {
			fmt.Println("HTTPS off: other computers call MegaPie at http:// again")
			if gateway.TLSOn() {
				fmt.Println("(still served over https://: --tls-cert is on)")
			}
			return nil
		}
		fmt.Println("HTTPS on: MegaPie answers at https:// too; this computer may still call http://")
		return httpsStatus()
	case "trust", "untrust":
		if len(args) != 1 {
			return errors.New("usage: megapie https " + args[0])
		}
		var t gateway.LocalTrust
		var err error
		if args[0] == "trust" {
			t, err = gateway.TrustLocal()
		} else {
			t, err = gateway.UntrustLocal()
		}
		if errors.Is(err, gateway.ErrTrustCanceled) {
			fmt.Println("canceled: nothing changed")
			return nil
		}
		if err != nil {
			return err
		}
		printTrust(t)
		if t.Trusted && !gateway.TLSOn() {
			fmt.Println("HTTPS is off: megapie https on to serve " + gateway.LocalURL())
		}
		return nil
	case "import":
		if len(args) < 2 {
			return errors.New("usage: megapie https import <cert.pem> [<key.pem>…]")
		}
		var files [][]byte
		for _, f := range args[1:] {
			b, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			files = append(files, b)
		}
		if err := gateway.ImportCert(files...); err != nil {
			return err
		}
		fmt.Println("imported: other computers are served this certificate over https://")
		if !gateway.HTTPSOn() && !gateway.TLSOn() {
			fmt.Println("HTTPS is off: megapie https on to serve it")
		}
		return httpsStatus()
	case "remove":
		if err := gateway.RemoveImportedCert(); err != nil {
			return err
		}
		fmt.Println("removed: MegaPie's CA signs the certificate served")
		return nil
	case "ca":
		rest, out, err := outFlag(args[1:])
		if err != nil {
			return err
		}
		if len(rest) != 0 {
			return errors.New("usage: megapie https ca [--out <folder>]")
		}
		b, fp, err := gateway.CA()
		if err != nil {
			return err
		}
		if out == "" {
			out = downloadsDir()
		}
		p := filepath.Join(out, "megapie-ca.crt")
		if err := certstore.WriteFile(p, b, 0o644); err != nil {
			return err
		}
		fmt.Println(p)
		fmt.Println("  SHA-256 " + fp)
		return nil
	}
	return fmt.Errorf("megapie https: unknown %q\n%s", args[0], httpsUsage)
}

func httpsStatus() error {
	state := "off"
	if gateway.TLSOn() {
		state = "only"
	}
	fmt.Println("HTTPS " + state)
	if !gateway.TLSOn() {
		return nil
	}
	fmt.Println("  this computer " + gateway.LocalURL())
	printTrust(gateway.LocalTrustNow())
	c, err := gateway.ServedCert()
	if err != nil {
		return err
	}
	from := map[string]string{"files": "--tls-cert " + c.File, "imported": "imported", "magpie": "MegaPie's CA"}[c.From]
	fmt.Printf("  certificate  %s · %s · until %s\n", from, strings.Join(c.Names, ", "), c.Until.Format("2006-01-02"))
	if c.From == "magpie" {
		_, fp, err := gateway.CA()
		if err != nil {
			return err
		}
		fmt.Println("  CA           " + gateway.CertStore().CAFile())
		fmt.Println("  SHA-256      " + fp)
		fmt.Println("  trust it on each computer that calls MegaPie: megapie https --help")
	}
	return nil
}

// printTrust says whether this computer trusts magpie's local CA.
func printTrust(t gateway.LocalTrust) {
	switch {
	case t.Trusted:
		fmt.Println("  trusted on this computer · local CA " + t.File)
		fmt.Println("  SHA-256      " + t.Fingerprint)
	default:
		fmt.Println("  not trusted on this computer: megapie https trust")
	}
}

// outFlag takes --out <folder> (or --out=<folder>) out of args.
func outFlag(args []string) (rest []string, out string, err error) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--out":
			if i+1 >= len(args) {
				return nil, "", errors.New("--out takes a folder")
			}
			i++
			out = args[i]
		case strings.HasPrefix(a, "--out="):
			out = strings.TrimPrefix(a, "--out=")
		case strings.HasPrefix(a, "-"):
			return nil, "", fmt.Errorf("unknown flag %s", a)
		default:
			rest = append(rest, a)
		}
	}
	return rest, out, nil
}

// downloadsDir is the Downloads folder the system keeps, else
// home/Downloads, else this folder.
func downloadsDir() string {
	home, _ := os.UserHomeDir()
	for _, d := range []string{appdir.Downloads(), filepath.Join(home, "Downloads")} {
		if fi, err := os.Stat(d); d != "" && err == nil && fi.IsDir() {
			return d
		}
	}
	return "."
}
