package sidecar

import (
	"fmt"
	"net/http"
	"testing"
)

// limitCounts: refused requests, at least one, all in got and none in other.
func limitCounts(t *testing.T, refused, got, other int64) {
	t.Helper()
	if refused == 0 || got != refused || other != 0 {
		t.Errorf("%d refused, %d counted, %d in the other counter", refused, got, other)
	}
}

func TestChatLimitedIsCounted(t *testing.T) {
	h := newHub(t, "general")
	c := ready(t, h, "alice")
	refused := int64(0)
	for range 3 * burst {
		c.Handle([]byte(`{"type":"history","channel":1}`))
		if m := next(t, c); m["about"] == "rate" {
			refused++
		}
	}
	limitCounts(t, refused, h.ChatLimited.Load(), h.APILimited.Load())
}

func TestAgentLimitedIsCounted(t *testing.T) {
	h := newHub(t, "general")
	srv := agentServer(t, h)
	refused := int64(0)
	for range 3 * burst {
		if code, _ := agentCall(t, srv, "GET", "/api/agent/channels", "r", nil); code == http.StatusTooManyRequests {
			refused++
		}
	}
	limitCounts(t, refused, h.APILimited.Load(), h.ChatLimited.Load())
}

func TestWebhookLimitedIsCounted(t *testing.T) {
	h, staff, _ := webhookHub(t)
	id, token := createWebhook(t, staff, h.channels[1].ID, "Spam")
	url := fmt.Sprintf("/api/webhooks/%d/%s", id, token)
	refused := int64(0)
	for range 3 * webhookBurst {
		if res := postWebhook(h, url, "application/json", `{"content":"x"}`); res.Code == http.StatusTooManyRequests {
			refused++
		}
	}
	limitCounts(t, refused, h.APILimited.Load(), h.ChatLimited.Load())
}
