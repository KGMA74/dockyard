package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDeleteOldDeliveries(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "dockyard.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	hook, err := s.CreateWebhook(Webhook{URL: "https://example.com", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{"delivered", "given up", "pending", "recent"} {
		if err := s.EnqueueDelivery(hook.ID, payload); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`UPDATE webhook_deliveries SET created_at = '2020-01-01T00:00:00.000Z' WHERE payload != 'recent'`,
		`UPDATE webhook_deliveries SET delivered_at = '2020-01-01T00:00:00Z' WHERE payload IN ('delivered', 'recent')`,
		`UPDATE webhook_deliveries SET attempts = 8 WHERE payload = 'given up'`,
	} {
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.DeleteOldDeliveries(time.Now().AddDate(0, 0, -30), 8); err != nil || n != 2 {
		t.Errorf("deleted %d, %v, want 2 (delivered and given up)", n, err)
	}
	var left string
	if err := s.DB().QueryRow(`SELECT group_concat(payload, ',') FROM webhook_deliveries`).Scan(&left); err != nil || left != "pending,recent" {
		t.Errorf("left: %q, %v", left, err)
	}
}
