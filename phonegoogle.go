// Package phonegoogle is the Google Voice and Meet marketplace module (phone-google):
// meetings.provider.v1 and phone.provider.v1 for the phone module.
package phonegoogle

import (
	"crypto/ed25519"
	"database/sql"
	"embed"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// ID is the module id from the manifest.
const ID = "phone-google"

// Version is the module version from the manifest.
const Version = "1.0.2"

// Prefix is where the core serves the module's pages.
const Prefix = "/m/" + ID

//go:embed package
var packageFS embed.FS

//go:embed pages
var pagesFS embed.FS

// Files returns the package files (manifest, pending.yaml, migrations) the kit reads.
func Files() (map[string][]byte, error) {
	dir, err := fs.Sub(packageFS, "package")
	if err != nil {
		return nil, err
	}
	return modulekit.Files(dir)
}

// BuildInstallable signs the installable package (pending parts held back).
func BuildInstallable(priv ed25519.PrivateKey) ([]byte, modulekit.InstallablePackage, error) {
	files, err := Files()
	if err != nil {
		return nil, modulekit.InstallablePackage{}, err
	}
	return modulekit.BuildInstallable(priv, files)
}

// Config is what the container gets: the core's address, its secrets and its own DB.
type Config struct {
	Core          string
	Token         string
	WebhookSecret string
	DB            *sql.DB
	HTTP          *http.Client
	Now           func() time.Time
	// SkewSeconds is how far a webhook timestamp may be from the module's clock; zero
	// means five minutes.
	SkewSeconds int
	// GoogleBaseURL is a harness-only override. Production uses fixed Google hosts.
	GoogleBaseURL string
	// Log receives the module's log lines. It never gets a typed token value.
	Log *log.Logger
}

// Server is the module's HTTP server.
type Server struct {
	c              Config
	tokenMu        sync.Mutex
	syncMu         sync.Mutex
	subscriptionMu sync.Mutex
	authHash       [32]byte
	certMu         sync.Mutex
	certs          map[string]string
	certsExpire    time.Time
	access         string
	expires        time.Time
	templates      *template.Template
	templateErr    error
}

// New returns the server.
func New(c Config) *Server {
	if c.HTTP == nil {
		c.HTTP = &http.Client{}
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = log.New(io.Discard, "", zero)
	}
	s := &Server{c: c}
	s.templates, s.templateErr = parseTemplates()
	return s
}

// Handler serves pages, agent JSON, contract operations and webhooks.
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	for _, rt := range s.routes() {
		handler := rt.handler
		// openapi.json holds no firm data, so the core and agents can read it without a token.
		if rt.Path != "/api/openapi.json" && (strings.HasPrefix(rt.Path, "/setup") || rt.Path == "/health" || strings.HasPrefix(rt.Path, "/api/")) {
			handler = s.authorize(rt.Path, rt.Admin, handler)
		}
		if strings.HasPrefix(rt.Path, layoutAPIPrefix) {
			handler = s.layoutReady(handler)
		}
		m.HandleFunc(rt.Method+" "+rt.Path, handler)
	}
	m.HandleFunc("POST /events", s.events)
	m.HandleFunc("POST /hooks/workspace-events", s.workspaceEvents)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	m.HandleFunc("GET /static/{name}", s.static)
	// The setup bar and Customize forms; the core changes only the viewer's layout.
	m.Handle("/layout/", modulekit.LayoutFormHandler(s.layoutClient()))
	return m
}

func (s *Server) now() time.Time { return s.c.Now().UTC() }
