package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNightlyOpenBot(t *testing.T) {
	const secret = "test-signing-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		stamp := r.Header.Get("X-OpenBot-Timestamp")
		id := r.Header.Get("X-OpenBot-Delivery-Id")
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(stamp + "." + id + "." + string(body)))
		want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if stamp == "" || id != "test-id" || r.Header.Get("X-OpenBot-Signature") != want ||
			r.Header.Get("Authorization") != "" || !strings.Contains(string(body), `"data":{"id":"test-id"`) {
			t.Errorf("unexpected Nightly OpenBot webhook: %s", body)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	t.Setenv("WEBHOOK_URL", server.URL)
	t.Setenv("WEBHOOK_FORMAT", "nightly-openbot")
	t.Setenv("OPENBOT_WEBHOOK_SECRET", secret)
	t.Setenv("WEBHOOK_BEARER_TOKEN", "unused")
	if err := deliver(event{"test-id", "huawei.steps.updated", "2026-12-05", "America/Sao_Paulo", 1234}); err != nil {
		t.Fatal(err)
	}
}

func TestDailySteps(t *testing.T) {
	const body = `{"group":[
		{"startTime":1597075200000,"sampleSet":[{"samplePoints":[{"dataTypeName":"com.huawei.continuous.steps.total","value":[{"fieldName":"steps","integerValue":9000},{"fieldName":"duration","integerValue":20}]}]}]},
		{"startTime":1597161600000,"sampleSet":[{"samplePoints":[]}]}
	]}`
	var input stepsResponse
	if err := json.Unmarshal([]byte(body), &input); err != nil {
		t.Fatal(err)
	}
	days, err := dailySteps(input, time.FixedZone("test", 8*3600))
	if err != nil || len(days) != 1 || days["2020-08-11"] != 9000 {
		t.Fatalf("unexpected totals: %v, %v", days, err)
	}
}

func TestMeetOpenBot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/api/publish" ||
			r.Header.Get("Idempotency-Key") != "test-id" || r.Header.Get("agentId") != "recipient" ||
			!strings.Contains(string(body), "agent:invoke") || !strings.Contains(string(body), "1234") {
			t.Errorf("unexpected webhook: %s %s %s", r.Method, r.URL.Path, body)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	t.Setenv("WEBHOOK_URL", server.URL+"/api/publish")
	t.Setenv("WEBHOOK_FORMAT", "meetopenbot")
	t.Setenv("OPENBOT_AGENT_ID", "recipient")
	if err := deliver(event{"test-id", "huawei.steps.demo", "2026-12-05", "America/Sao_Paulo", 1234}); err != nil {
		t.Fatal(err)
	}
}
