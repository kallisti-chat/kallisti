package config

import (
	"strings"
	"testing"
)

func TestMetricsListen(t *testing.T) {
	for _, c := range []struct {
		value string
		ok    bool
	}{
		{"", true},
		{":9464", true},
		{"127.0.0.1:9464", true},
		{"localhost:9464", true},
		{"[::1]:9464", true},
		{"9464", false},
		{"127.0.0.1", false},
		{"127.0.0.1:", false},
		{"127.0.0.1:0", false},
		{"127.0.0.1:http", false},
		{"127.0.0.1:70000", false},
		{"::1:9464", false}, // IPv6 needs brackets
		{":8080", false},    // LISTEN_PORT's default
		{"127.0.0.1:8080", false},
	} {
		got, err := Parse(env(map[string]string{"MUMBLE_HOST": "voice.example.org", "ALLOWED_ORIGINS": "*", "METRICS_LISTEN": c.value}))
		switch {
		case c.ok && (err != nil || got.MetricsListen != c.value):
			t.Errorf("%q: got %q, %v", c.value, got.MetricsListen, err)
		case !c.ok && (err == nil || !strings.Contains(err.Error(), "METRICS_LISTEN")):
			t.Errorf("%q: not refused: %v", c.value, err)
		}
	}
}
