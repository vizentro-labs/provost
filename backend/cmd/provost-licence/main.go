// Command provost-licence is the vendor-side tool for enterprise licences. It is not needed to run Provost.
//
//	provost-licence keygen
//	provost-licence issue -key <base64 private key> -customer "Acme" -features multi_sso,scim -days 365
//	provost-licence inspect -pub <base64 public key> <licence>
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vizentro-labs/provost/internal/licence"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: provost-licence keygen | issue | inspect")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "keygen":
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		fmt.Println("public (compile into builds):", base64.StdEncoding.EncodeToString(pub))
		fmt.Println("private (keep offline):      ", base64.StdEncoding.EncodeToString(priv))
	case "issue":
		fs := flag.NewFlagSet("issue", flag.ExitOnError)
		key := fs.String("key", "", "base64 private key")
		customer := fs.String("customer", "", "customer name")
		feats := fs.String("features", strings.Join(licence.AllFeatures, ","), "comma separated features")
		days := fs.Int("days", 365, "validity in days")
		users := fs.Int("max-users", 0, "informational seat count")
		_ = fs.Parse(os.Args[2:])
		raw, err := base64.StdEncoding.DecodeString(*key)
		if err != nil || len(raw) != ed25519.PrivateKeySize || *customer == "" {
			fmt.Fprintln(os.Stderr, "need -key (base64 ed25519 private key) and -customer")
			os.Exit(2)
		}
		now := time.Now().UTC()
		for _, f := range strings.Split(*feats, ",") {
			ok := false
			for _, a := range licence.AllFeatures {
				ok = ok || a == f
			}
			if !ok {
				fmt.Fprintln(os.Stderr, "unknown feature:", f)
				os.Exit(2)
			}
		}
		fmt.Println(licence.Sign(raw, licence.Payload{Customer: *customer, Features: strings.Split(*feats, ","), IssuedAt: now, ExpiresAt: now.AddDate(0, 0, *days), MaxUsers: *users}))
	case "inspect":
		fs := flag.NewFlagSet("inspect", flag.ExitOnError)
		pub := fs.String("pub", "", "base64 public key")
		_ = fs.Parse(os.Args[2:])
		m := licence.New(*pub, fs.Arg(0))
		fmt.Printf("%+v\n", m.Status())
	default:
		fmt.Fprintln(os.Stderr, "unknown command")
		os.Exit(2)
	}
}
