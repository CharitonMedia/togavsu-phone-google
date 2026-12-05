// Command phone-google runs the Google Voice and Meet module, or packages it.
//
//	phone-google serve -core http://core:8080 -secrets /run/secrets -db-host postgres:5432 -db-name togavsu
//	phone-google package -key signing.key -out phone-google.signed.json
package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	phonegoogle "github.com/CharitonMedia/togavsu-phone-google"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	_ "github.com/jackc/pgx/v5/stdlib"
)

const (
	zero  = int(0)
	one   = zero + 1
	two   = one + one
	three = two + one
	four  = two + two
)

func fileMode() int {
	return (four+two)<<(two*three) | four<<three | four
}

func main() {
	log.SetFlags(zero)
	args := os.Args[one:]
	if len(args) < one {
		log.Fatal("usage: phone-google serve|package [flags]")
	}
	switch args[zero] {
	case "serve":
		serve(args[one:])
	case "package":
		pack(args[one:])
	default:
		log.Fatalf("unknown command %q", args[zero])
	}
}

func secret(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		log.Fatalf("secret %s: %v", name, err)
	}
	return strings.TrimSpace(string(b))
}

func optional(dir, name, fallback string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || strings.TrimSpace(string(b)) == "" {
		return fallback
	}
	return strings.TrimSpace(string(b))
}

func serve(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	listen := fs.String("listen", ":8080", "address to listen on")
	core := fs.String("core", "http://core:8080", "core base URL inside the stack")
	dir := fs.String("secrets", "/run/secrets", "directory of Docker secrets")
	host := fs.String("db-host", "postgres:5432", "Postgres host:port")
	name := fs.String("db-name", "togavsu", "database name")
	_ = fs.Parse(args)
	schema := optional(*dir, "togavsu_db_schema", "mod_phone_google")
	u := url.URL{Scheme: "postgres", User: url.UserPassword(secret(*dir, "togavsu_db_role"), secret(*dir, "togavsu_db_password")),
		Host: *host, Path: "/" + *name, RawQuery: url.Values{"search_path": {schema}}.Encode()}
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		log.Fatal(err)
	}
	srv := phonegoogle.New(phonegoogle.Config{
		Core: *core, Token: secret(*dir, "togavsu_api_token"),
		WebhookSecret: secret(*dir, "togavsu_webhook_secret"), DB: db,
		Log: log.New(os.Stderr, "", log.LstdFlags),
	})
	go srv.Run(context.Background())
	log.Printf("phone-google listening on %s", *listen)
	log.Fatal(http.ListenAndServe(*listen, srv.Handler()))
}

func pack(args []string) {
	fs := flag.NewFlagSet("package", flag.ExitOnError)
	keyFile := fs.String("key", "", "file holding the author's base64 Ed25519 signing seed")
	out := fs.String("out", "phone-google.signed.json", "signed package file to write")
	_ = fs.Parse(args)
	if *keyFile == "" {
		log.Fatal("package: -key is required")
	}
	text, err := os.ReadFile(*keyFile)
	if err != nil {
		log.Fatal(err)
	}
	priv, err := modulekit.ParseSeed(string(text))
	if err != nil {
		log.Fatal(err)
	}
	files, err := phonegoogle.Files()
	if err != nil {
		log.Fatal(err)
	}
	signed, ip, err := modulekit.BuildInstallable(priv, files)
	if err != nil {
		log.Fatal(err)
	}
	for _, h := range ip.Held {
		fmt.Fprintln(os.Stderr, h.String())
	}
	for _, e := range ip.Unused {
		fmt.Fprintf(os.Stderr, "pending %s (%s) holds nothing back\n", e.Part(), e.Core)
	}
	if err := os.WriteFile(*out, signed, os.FileMode(fileMode())); err != nil {
		log.Fatal(err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	fmt.Printf("wrote %s, signed by key %s\npublic key:\n%s", *out, modulekit.KeyID(pub), modulekit.PublicKeyPEM(pub))
}
