package phonegoogle

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// GoogleScopes is also rendered on the setup tab. Drive access is only for Meet recordings.
const GoogleScopes = "https://www.googleapis.com/auth/calendar.events https://www.googleapis.com/auth/meetings.space.readonly https://www.googleapis.com/auth/drive.meet.readonly https://www.googleapis.com/auth/admin.reports.audit.readonly https://www.googleapis.com/auth/admin.directory.user.readonly https://www.googleapis.com/auth/pubsub"
const jwtLifetimeSeconds = sixty * sixty
const tokenRefreshLeadSeconds = sixty

func signJWT(key *rsa.PrivateKey, kid string, claims any) (string, error) {
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid})
	b, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	msg := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(msg))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return msg + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (s *Server) accessToken(ctx context.Context, force bool) (string, error) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	// Hash only: never retain a second copy of runtime credentials in the cache.
	valuesSnapshot, err := s.settings(ctx)
	if err != nil {
		return "", errors.New("Google sign-in settings could not be read")
	}
	settings := map[string]string{}
	for _, key := range []string{"auth_mode", "impersonate_user", "service_account_json", "oauth_client_id", "oauth_client_secret", "oauth_refresh_token"} {
		settings[key] = valuesSnapshot[key]
	}
	rawSettings, _ := json.Marshal(settings)
	authHash := sha256.Sum256(rawSettings)
	if !force && authHash == s.authHash && s.access != "" && s.now().Add(secondsDuration(tokenRefreshLeadSeconds)).Before(s.expires) {
		return s.access, nil
	}
	endpoint := "https://oauth2.googleapis.com/token"
	values := url.Values{}
	mode := settings["auth_mode"]
	if mode == "oauth" {
		values.Set("grant_type", "refresh_token")
		values.Set("client_id", settings["oauth_client_id"])
		values.Set("client_secret", settings["oauth_client_secret"])
		values.Set("refresh_token", settings["oauth_refresh_token"])
		if values.Get("client_id") == "" || values.Get("client_secret") == "" || values.Get("refresh_token") == "" {
			return "", errors.New("Google sign-in settings are incomplete")
		}
	} else if mode == "service_account" || mode == "" {
		var cfg struct {
			ClientEmail  string `json:"client_email"`
			PrivateKey   string `json:"private_key"`
			PrivateKeyID string `json:"private_key_id"`
			TokenURI     string `json:"token_uri"`
		}
		if json.Unmarshal([]byte(settings["service_account_json"]), &cfg) != nil {
			return "", errors.New("Google sign-in settings are incomplete")
		}
		block, _ := pem.Decode([]byte(cfg.PrivateKey))
		if block == nil {
			return "", errors.New("Google sign-in key is invalid")
		}
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return "", errors.New("Google sign-in key is invalid")
		}
		key, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return "", errors.New("Google sign-in key is invalid")
		}
		sub := settings["impersonate_user"]
		if cfg.ClientEmail == "" || sub == "" {
			return "", errors.New("Google sign-in settings are incomplete")
		}
		if cfg.TokenURI != "" && cfg.TokenURI != endpoint {
			return "", errors.New("Google token URI is invalid")
		}
		assertion, err := signJWT(key, cfg.PrivateKeyID, map[string]any{"iss": cfg.ClientEmail, "sub": sub, "aud": endpoint, "scope": GoogleScopes, "iat": s.now().Unix(), "exp": s.now().Add(secondsDuration(jwtLifetimeSeconds)).Unix()})
		if err != nil {
			return "", errors.New("Google sign-in failed")
		}
		values.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
		values.Set("assertion", assertion)
	} else {
		return "", errors.New("Google sign-in mode is invalid")
	}
	if s.c.GoogleBaseURL != "" {
		endpoint = strings.TrimRight(s.c.GoogleBaseURL, "/") + "/token"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return "", errors.New("Google sign-in failed")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.c.HTTP.Do(req)
	if err != nil {
		return "", errors.New("Google sign-in failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		s.c.Log.Printf("Google token status %d", resp.StatusCode)
		return "", errors.New("Google sign-in failed")
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, int64(maxEventBytes))).Decode(&out) != nil || out.AccessToken == "" || out.ExpiresIn <= zero {
		return "", errors.New("Google sign-in failed")
	}
	s.authHash = authHash
	s.access = out.AccessToken
	s.expires = s.now().Add(secondsDuration(out.ExpiresIn))
	return s.access, nil
}
