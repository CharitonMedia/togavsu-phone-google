package acceptance

import (
	"bytes"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	phonegoogle "github.com/CharitonMedia/togavsu-phone-google"
	"github.com/CharitonMedia/togavsu-phone-google/internal/googlefake"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

type kit struct {
	*coretest.Core
	t              *testing.T
	logs           *syncBuffer
	fake           *googlefake.Server
	signed         []byte
	priv           ed25519.PrivateKey
	server         *phonegoogle.Server
	handler        http.Handler
	db             *sql.DB
	secret         string
	offset         atomic.Int64
	failPush       atomic.Bool
	failLimitRead  atomic.Bool
	refuseSettings atomic.Bool
	poisonStatus   atomic.Int64
	poisonCalls    atomic.Int64
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newKit(t *testing.T) *kit {
	t.Helper()
	c := coretest.New(t)
	fake := googlefake.New()
	t.Cleanup(fake.Close)
	k := &kit{Core: c, t: t, logs: &syncBuffer{}, fake: fake}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("module log:\n%s", k.logs.String())
		}
	})
	c.Serve(phonegoogle.ID, func(m coretest.Module) http.Handler {
		k.db = m.DB
		k.secret = m.WebhookSecret
		k.server = phonegoogle.New(phonegoogle.Config{
			Core: m.CoreURL, Token: m.Token, WebhookSecret: m.WebhookSecret, DB: m.DB,
			HTTP: phonegoogle.GuardedClient(&http.Client{Transport: testTransport{base: http.DefaultTransport, k: k}}), GoogleBaseURL: fake.URL(),
			Now:         func() time.Time { return time.Now().Add(time.Duration(k.offset.Load()) * time.Second) },
			SkewSeconds: 300, Log: log.New(k.logs, "", 0),
		})
		k.handler = k.server.Handler()
		return k.handler
	})
	// Fixture phone consumer that records contract events and can call provider ops.
	c.Serve("phone-fixture", func(m coretest.Module) http.Handler {
		return newFixture(m).Handler()
	})
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	k.priv = priv
	files, err := phonegoogle.Files()
	if err != nil {
		t.Fatal(err)
	}
	k.signed, _, err = modulekit.BuildInstallable(priv, files)
	if err != nil {
		t.Fatal(err)
	}
	c.TrustKey("phone-google test key", pub)
	fxPub, fxPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	fxSigned, err := buildFixture(fxPriv)
	if err != nil {
		t.Fatal(err)
	}
	c.TrustKey("phone-fixture test key", fxPub)
	c.Install(k.signed)
	c.ApproveAll(phonegoogle.ID)
	c.Install(fxSigned)
	c.ApproveAll("phone-fixture")
	k.linkContracts()
	k.setSetting("phone_consumer_id", "phone-fixture")
	for key, value := range fake.OAuthSettings() {
		k.setSetting(key, value)
	}

	return k
}

func (k *kit) linkContracts() {
	k.t.Helper()
	for _, contract := range []string{"phone.provider.v1", "meetings.provider.v1"} {
		r := k.Admin.Do("POST", "/api/v1/modules/contract-links", map[string]any{
			"contract": contract, "consumer_id": "phone-fixture", "provider_id": phonegoogle.ID,
		})
		if r.Code != http.StatusCreated && r.Code != http.StatusOK {
			k.t.Fatalf("link %s: %d %s", contract, r.Code, r.Body)
		}
	}
}

func (k *kit) setSetting(key, value string) {
	k.t.Helper()
	r := k.Admin.Do("PUT", "/api/v1/modules/"+phonegoogle.ID+"/settings", map[string]string{key: value})
	if r.Code != http.StatusOK && r.Code != http.StatusNoContent {
		k.t.Fatalf("set setting %s: %d %s", key, r.Code, r.Body)
	}
}

func (k *kit) moduleDo(method, path string, body any) coretest.Resp {
	k.t.Helper()
	tok := k.ContextFor(coretest.Admin, phonegoogle.ID, "")
	cli := k.ModuleClient(phonegoogle.ID)
	return cli.Do(method, "/m/"+phonegoogle.ID+path, body, "X-Togavsu-Context-Token", tok)
}

func (k *kit) consumerCall(contract, operation string, input any) map[string]any {
	k.t.Helper()
	body := map[string]any{
		"request_id": fmt.Sprintf("%s-%d", operation, time.Now().UnixNano()),
		"input":      input,
	}
	cli := k.ModuleClient("phone-fixture")
	r := cli.Do("POST", "/api/v1/modules/contracts/"+contract+"/"+operation, body)
	if r.Code != http.StatusOK {
		k.t.Fatalf("contract %s/%s: %d %s", contract, operation, r.Code, r.Body)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(r.Body), &out); err != nil {
		k.t.Fatal(err)
	}
	return out
}

func (k *kit) fixture() *fixtureState {
	k.t.Helper()
	return fixtureFor(k.Last("phone-fixture").Secrets["togavsu_api_token"])
}

// --- fixture phone consumer ---

type fixtureState struct {
	mu     sync.Mutex
	events []map[string]any
	filed  []string
}

var fixtures sync.Map // token -> *fixtureState

func fixtureFor(token string) *fixtureState {
	v, _ := fixtures.LoadOrStore(token, &fixtureState{})
	return v.(*fixtureState)
}

type fixtureMod struct {
	token, secret, core string
	st                  *fixtureState
}

func newFixture(m coretest.Module) *fixtureMod {
	st := fixtureFor(m.Token)
	return &fixtureMod{token: m.Token, secret: m.WebhookSecret, core: m.CoreURL, st: st}
}

func (f *fixtureMod) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /events", f.events)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	return mux
}

func (f *fixtureMod) events(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if modulekit.VerifyWebhookHeaders(f.secret, r.Header, body, time.Now(), 0) != nil {
		http.Error(w, "Invalid core signature", http.StatusUnauthorized)
		return
	}
	var envelope struct {
		Payload map[string]any `json:"payload"`
	}
	if json.Unmarshal(body, &envelope) != nil || envelope.Payload == nil {
		http.Error(w, "Invalid contract envelope", http.StatusBadRequest)
		return
	}
	ev := envelope.Payload
	f.st.mu.Lock()
	f.st.events = append(f.st.events, ev)
	f.st.mu.Unlock()
	// When a meeting.recording.ready arrives with transcript_ref, fetch and "file" it.
	action, _ := ev["event"].(string)
	data, _ := ev["data"].(map[string]any)
	if strings.Contains(action, "meeting.recording.ready") && data != nil {
		if ref, ok := data["transcript_ref"].(string); ok && ref != "" {
			req := map[string]any{"request_id": "file-" + ref, "input": map[string]any{"ref": ref}}
			raw, _ := json.Marshal(req)
			httpReq, _ := http.NewRequest(http.MethodPost, strings.TrimRight(f.core, "/")+"/api/v1/modules/contracts/meetings.provider.v1/transcript", bytes.NewReader(raw))
			httpReq.Header.Set("Authorization", "Bearer "+f.token)
			httpReq.Header.Set("Content-Type", "application/json")
			resp, err := phonegoogle.GuardedClient(nil).Do(httpReq)
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				var out map[string]any
				_ = json.Unmarshal(b, &out)
				if ok, _ := out["ok"].(bool); ok {
					if res, _ := out["result"].(map[string]any); res != nil {
						if text, _ := res["text"].(string); text != "" {
							f.st.mu.Lock()
							f.st.filed = append(f.st.filed, text)
							f.st.mu.Unlock()
						}
					}
				}
			}
		}
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"handled":true}`))
}

func buildFixture(priv ed25519.PrivateKey) ([]byte, error) {
	manifest := []byte(`id: phone-fixture
name: Phone fixture
version: "1.0.0"
author: Chariton Media
homepage: https://example.com/phone-fixture
license: Same as Togavsu
price: Free
container:
  image: ghcr.io/charitonmedia/togavsu-phone-fixture
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  port: 8080
  events: /events
permissions:
  - scope: contracts:call
    reason: Consume phone and meetings provider contracts in tests.
consumes:
  - contract: phone.provider.v1
  - contract: meetings.provider.v1
help:
  heading: Phone fixture
  pages:
    - id: overview
      title: Phone fixture
      keywords: [test]
      covers: []
      body: |
        Test fixture consumer for phone-google acceptance.
`)
	files := map[string][]byte{
		"togavsu-module.yaml": manifest,
	}
	return modulekit.Build(priv, files)
}

type testTransport struct {
	base http.RoundTripper
	k    *kit
}

func (t testTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/api/v1/settings/modules.contract_call_max_bytes" && t.k.failLimitRead.Load() {
		return nil, errors.New("synthetic limit read failure")
	}

	if r.URL.Path == "/api/v1/modules/phone-google/settings" && t.k.refuseSettings.Load() {
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
	}
	if strings.HasSuffix(r.URL.Path, "/events") && strings.Contains(r.URL.Path, "/contracts/") && t.k.poisonStatus.Load() > 0 {
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if bytes.Contains(raw, []byte(`"source_event":"poison"`)) {
			t.k.poisonCalls.Add(1)
			return &http.Response{StatusCode: int(t.k.poisonStatus.Load()), Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"message":"synthetic upstream secret body"}`)), Request: r}, nil
		}
	}
	if strings.HasSuffix(r.URL.Path, "/events") && strings.Contains(r.URL.Path, "/contracts/") && t.k.failPush.CompareAndSwap(true, false) {
		return nil, errors.New("synthetic broker failure")
	}
	return t.base.RoundTrip(r)
}
