package logger

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestNew_JSONFormatAndLevelFiltering(t *testing.T) {
	var buf bytes.Buffer
	log, err := New("warn", &buf)
	if err != nil {
		t.Fatalf("New() returned error: %v", err)
	}

	log.Info("should be filtered")
	if buf.Len() != 0 {
		t.Fatalf("expected info log to be filtered at warn level, got %q", buf.String())
	}

	log.Warn("health check degraded", "component", "database")

	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatalf("expected valid JSON log line, got error: %v (raw=%q)", err, buf.String())
	}
	if record["level"] != "WARN" {
		t.Fatalf("expected level WARN, got %v", record["level"])
	}
	if record["msg"] != "health check degraded" {
		t.Fatalf("expected msg 'health check degraded', got %v", record["msg"])
	}
	if record["component"] != "database" {
		t.Fatalf("expected component 'database', got %v", record["component"])
	}
	ts, ok := record["time"].(string)
	if !ok || !strings.HasSuffix(ts, "Z") {
		t.Fatalf("expected UTC RFC3339 timestamp ending with Z, got %v", record["time"])
	}
}

func TestNew_InvalidLevel(t *testing.T) {
	if _, err := New("verbose", nil); err == nil {
		t.Fatal("expected error for unsupported log level")
	}
}

func TestRedactDSN(t *testing.T) {
	urlDSN := "postgres://reqora_app:my-secret-pass@ep-demo-pooler.aws.neon.tech/neondb?sslmode=require"
	redactedURL := RedactDSN(urlDSN)
	if strings.Contains(redactedURL, "my-secret-pass") {
		t.Fatalf("RedactDSN leaked URL password: %s", redactedURL)
	}
	if !strings.Contains(redactedURL, "ep-demo-pooler.aws.neon.tech") {
		t.Fatalf("RedactDSN should preserve host for diagnostics: %s", redactedURL)
	}

	kvDSN := "host=localhost port=5432 user=reqora_app password=my-secret-pass dbname=reqora"
	redactedKV := RedactDSN(kvDSN)
	if strings.Contains(redactedKV, "my-secret-pass") {
		t.Fatalf("RedactDSN leaked keyword/value password: %s", redactedKV)
	}
}
