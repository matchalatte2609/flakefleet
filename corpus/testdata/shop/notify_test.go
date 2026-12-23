package shop

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const relayEnv = "SHOP_WEBHOOK_RELAY"

// TestMain also serves as the webhook relay process. The relay ends by itself so
// that it cannot be left running for long.
func TestMain(m *testing.M) {
	if os.Getenv(relayEnv) != "" {
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestNotificationPrefersEmailWhenBothArrive(t *testing.T) {
	email, sms := make(chan Notice, 1), make(chan Notice, 1)
	email <- Notice{Channel: "email", Text: "shipped"}
	sms <- Notice{Channel: "sms", Text: "shipped"}
	if got := FirstDelivery(email, sms); got.Channel != "email" {
		t.Errorf("delivered by %s, want email", got.Channel)
	}
}

func TestOutboxSendsQueuedNotices(t *testing.T) {
	o := NewOutbox()
	o.Queue(Notice{Channel: "email", Text: "placed"})
	o.Queue(Notice{Channel: "email", Text: "shipped"})
	o.Drain(2)
}

func TestOutboxFlushesDuplicateNotices(t *testing.T) {
	o := NewOutbox()
	seen := map[Notice]bool{}
	for _, n := range []Notice{{"sms", "placed"}, {"sms", "placed"}} {
		if !seen[n] {
			seen[n] = true
			o.Queue(n)
		}
	}
	t.Log("waiting for 2 notices")
	o.Drain(2)
}

func TestWebhookRelayDeliversReceipt(t *testing.T) {
	relay := exec.Command(os.Args[0])
	relay.Env = append(os.Environ(), relayEnv+"=1")
	relay.Stdout, relay.Stderr = os.Stdout, os.Stderr
	if err := relay.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = relay.Process.Kill()
		_ = relay.Wait()
	})
	t.Log("relay started, waiting for the receipt")
	AwaitFile(filepath.Join(t.TempDir(), "receipt"))
}
