package phonegoogle

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) verifyPubSub(ctx context.Context, bearer string) bool {
	if !strings.HasPrefix(bearer, "Bearer ") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(bearer, "Bearer "), ".")
	if len(parts) != three {
		return false
	}
	var h struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	var c struct {
		Issuer        string `json:"iss"`
		Audience      string `json:"aud"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Expiry        int64  `json:"exp"`
		Issued        int64  `json:"iat"`
	}
	hb, e := base64.RawURLEncoding.DecodeString(parts[zero])
	if e != nil || json.Unmarshal(hb, &h) != nil || h.Alg != "RS256" {
		return false
	}
	cb, e := base64.RawURLEncoding.DecodeString(parts[one])
	if e != nil || json.Unmarshal(cb, &c) != nil {
		return false
	}
	audience, email := s.setting(ctx, "workspace_events_audience"), s.setting(ctx, "workspace_events_service_account_email")
	if audience == "" || email == "" || (c.Issuer != "https://accounts.google.com" && c.Issuer != "accounts.google.com") || c.Audience != audience || c.Email != email || !c.EmailVerified || c.Expiry <= s.now().Unix() || c.Issued > s.now().Unix() {
		return false
	}
	certs, e := s.googleCerts(ctx)
	if e != nil {
		return false
	}
	block, _ := pem.Decode([]byte(certs[h.Kid]))
	if block == nil {
		return false
	}
	cert, e := x509.ParseCertificate(block.Bytes)
	if e != nil {
		return false
	}
	key, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return false
	}
	sig, e := base64.RawURLEncoding.DecodeString(parts[two])
	if e != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[zero] + "." + parts[one]))
	return rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) == nil
}

type workspaceNotice struct {
	Message struct {
		ID         string            `json:"messageId"`
		Data       string            `json:"data"`
		Attributes map[string]string `json:"attributes"`
	} `json:"message"`
}

func (s *Server) workspaceEvents(w http.ResponseWriter, r *http.Request) {
	body, e := io.ReadAll(io.LimitReader(r.Body, int64(maxEventBytes)))
	if e != nil || !json.Valid(body) {
		http.Error(w, "Invalid push body", http.StatusBadRequest)
		return
	}
	var notice workspaceNotice
	if json.Unmarshal(body, &notice) != nil {
		http.Error(w, "Invalid push body", http.StatusBadRequest)
		return
	}
	verified := s.verifyPubSub(r.Context(), r.Header.Get("Authorization"))
	if want := s.setting(r.Context(), "workspace_events_channel_token"); want != "" {
		verified = verified && subtle.ConstantTimeCompare([]byte(want), []byte(r.URL.Query().Get("token"))) == one
	}
	id := notice.Message.ID
	if id == "" {
		sum := sha256.Sum256(body)
		id = "dismissed:" + hex.EncodeToString(sum[:])
		verified = false
	}
	// Dismissed notices do not reserve the authenticated Pub/Sub message id.
	if !verified {
		id = "dismissed:" + id
	}
	res, e := s.c.DB.ExecContext(r.Context(), `INSERT INTO workspace_pushes(message_id,body,dismissed,received_at) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, body, !verified, s.now())
	if e != nil {
		http.Error(w, "Push could not be stored", http.StatusServiceUnavailable)
		return
	}
	if !verified {
		http.Error(w, "Push identity did not verify", http.StatusUnauthorized)
		return
	}
	added, e := res.RowsAffected()
	if e != nil {
		http.Error(w, "Push could not be stored", http.StatusServiceUnavailable)
		return
	}
	// Only stored rows are processed. A failed import remains retryable after acknowledgement.
	if added > int64(zero) {
		if s.retryWorkspacePushes(r.Context()) != nil {
			s.c.Log.Print("Workspace stored push processing failed")
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"stored": true})
}
func (s *Server) retryWorkspacePushes(ctx context.Context) error {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT message_id,body FROM workspace_pushes WHERE NOT dismissed AND NOT processed ORDER BY received_at`)
	if err != nil {
		return err
	}
	type push struct {
		id   string
		body []byte
	}
	var pending []push
	for rows.Next() {
		var p push
		if err = rows.Scan(&p.id, &p.body); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	var firstErr error
	for _, p := range pending {
		id, eventType, valid := decodeWorkspacePush(p.body)
		if !valid {
			if _, err = s.c.DB.ExecContext(ctx, `UPDATE workspace_pushes SET dismissed=true WHERE message_id=$1`, p.id); err != nil && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err = s.ingestConferenceEvent(ctx, id, eventType); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if _, err = s.c.DB.ExecContext(ctx, `UPDATE workspace_pushes SET processed=true WHERE message_id=$1`, p.id); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
func decodeWorkspacePush(body []byte) (string, string, bool) {
	var notice workspaceNotice
	if json.Unmarshal(body, &notice) != nil {
		return "", "", false
	}
	eventType := notice.Message.Attributes["ce-type"]
	if eventType == "" {
		eventType = "google.workspace.meet.conference.v2.ended"
	}
	supported := false
	for _, kind := range meetEventTypes {
		if kind == eventType {
			supported = true
		}
	}
	if !supported {
		return "", "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(notice.Message.Data)
	if err != nil {
		return "", "", false
	}
	var inner struct {
		ConferenceRecord struct {
			Name string `json:"name"`
		} `json:"conferenceRecord"`
		Transcript struct {
			Name string `json:"name"`
		} `json:"transcript"`
		Recording struct {
			Name string `json:"name"`
		} `json:"recording"`
	}
	if json.Unmarshal(decoded, &inner) != nil {
		return "", "", false
	}
	id := inner.ConferenceRecord.Name
	if id == "" {
		id = inner.Transcript.Name
	}
	if id == "" {
		id = inner.Recording.Name
	}
	parts := strings.Split(id, "/")
	if len(parts) < two || parts[zero] != "conferenceRecords" || parts[one] == "" {
		return "", "", false
	}
	return strings.Join(parts[:two], "/"), eventType, true
}

func (s *Server) googleCerts(ctx context.Context) (map[string]string, error) {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	if s.certs != nil && s.now().Before(s.certsExpire) {
		return s.certs, nil
	}
	endpoint := "https://www.googleapis.com/oauth2/v1/certs"
	if s.c.GoogleBaseURL != "" {
		endpoint = strings.TrimRight(s.c.GoogleBaseURL, "/") + "/oauth2/v1/certs"
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if e != nil {
		return nil, fmt.Errorf("Google certificates could not be read")
	}
	resp, e := s.c.HTTP.Do(req)
	if e != nil {
		return nil, fmt.Errorf("Google certificates could not be read")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Google certificates could not be read")
	}
	var certs map[string]string
	if json.NewDecoder(io.LimitReader(resp.Body, int64(maxEventBytes))).Decode(&certs) != nil {
		return nil, fmt.Errorf("Google certificates could not be read")
	}

	// Cache only for the lifetime the certificate endpoint explicitly permits.
	var maxAge int
	for _, directive := range strings.Split(resp.Header.Get("Cache-Control"), ",") {
		key, value, found := strings.Cut(strings.TrimSpace(directive), "=")
		if key == "no-store" || key == "no-cache" {
			return certs, nil
		}
		if found && key == "max-age" {
			maxAge, _ = strconv.Atoi(strings.Trim(value, "\""))
		}
	}
	age, _ := strconv.Atoi(resp.Header.Get("Age"))
	if age > zero {
		maxAge -= age
	}
	if maxAge > zero {
		s.certs = certs
		s.certsExpire = s.now().Add(secondsDuration(maxAge))
	}
	return certs, nil
}
