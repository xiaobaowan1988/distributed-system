package config

import (
	"strings"
	"testing"
)

const good = `{"tick":"10ms","election_ticks":10,"heartbeat_ticks":1,"max_drift":0.05,
"max_latency":"5ms","client_timeout":"100ms","client_budget":"2s","session_ttl":"1m",
"group_size":3,"capacity":2,"max_queue":15}`

func TestLoad(t *testing.T) {
	if _, err := Load([]byte(good)); err != nil {
		t.Fatal(err)
	}
	bad := strings.NewReplacer(`"session_ttl":"1m"`, `"session_ttl":"3s"`, `"group_size":3`, `"group_size":4`).Replace(good)
	_, err := Load([]byte(bad))
	if err == nil || !strings.Contains(err.Error(), "session_ttl") || !strings.Contains(err.Error(), "group_size") {
		t.Fatalf("got %v", err)
	}
	if _, err := Load([]byte(strings.Replace(good, `"10ms"`, `10`, 1))); err == nil {
		t.Fatal("a bare number was accepted as a duration")
	}
	if _, err := Load([]byte(strings.Replace(good, `"tick"`, `"tik"`, 1))); err == nil {
		t.Fatal("an unknown field was accepted")
	}
}
