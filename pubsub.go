package phonegoogle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Pub/Sub caps pull batches at 1000; keep our request within that API limit.
const pubsubPullBatch = ten * ten * ten

func (s *Server) pullWorkspacePushes(ctx context.Context) error {
	subscription := s.setting(ctx, "workspace_events_pull_subscription")
	if subscription == "" {
		return nil
	}
	parts := strings.Split(subscription, "/")
	if len(parts) != four || parts[zero] != "projects" || parts[two] != "subscriptions" || parts[one] == "" || parts[three] == "" {
		return fmt.Errorf("Pub/Sub pull subscription is invalid")
	}
	g, err := s.google(ctx)
	if err != nil {
		return err
	}
	var result struct {
		Messages []struct {
			AckID   string          `json:"ackId"`
			Message json.RawMessage `json:"message"`
		} `json:"receivedMessages"`
	}
	if err = g.do(ctx, http.MethodPost, "/v1/"+subscription+":pull", map[string]any{"maxMessages": pubsubPullBatch}, &result); err != nil {
		return err
	}
	var ackIDs []string
	var firstErr error
	for _, message := range result.Messages {
		var notice workspaceNotice
		noticeBody, err := json.Marshal(map[string]json.RawMessage{"message": message.Message})
		if err != nil || json.Unmarshal(noticeBody, &notice) != nil || message.AckID == "" {
			if firstErr == nil {
				firstErr = fmt.Errorf("Pub/Sub message is incomplete")
			}
			continue
		}
		id := notice.Message.ID
		dismissed := id == ""
		if dismissed {
			sum := sha256.Sum256(noticeBody)
			id = "dismissed:" + hex.EncodeToString(sum[:])
		}
		// The authenticated pull API is the source of identity; push OIDC is separate.
		_, err = s.c.DB.ExecContext(ctx, `INSERT INTO workspace_pushes(message_id,body,dismissed,received_at) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, noticeBody, dismissed, s.now())
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		// Conflict means an earlier durable receipt already owns this message id.
		ackIDs = append(ackIDs, message.AckID)
	}
	if len(ackIDs) > zero {
		if err = g.do(ctx, http.MethodPost, "/v1/"+subscription+":acknowledge", map[string]any{"ackIds": ackIDs}, nil); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
