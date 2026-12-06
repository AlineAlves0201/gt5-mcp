package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMCPReadsCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "steps.json")
	now := time.Now().UTC()
	yesterday := now.AddDate(0, 0, -1).Format(time.DateOnly)
	today := now.Format(time.DateOnly)
	if err := saveSteps(path, map[string]int64{yesterday: 1234}, now); err != nil {
		t.Fatal(err)
	}
	handler := mcpHandler(path, "test-token", time.UTC)
	request := func(bearer, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", bearer)
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		return resp
	}
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if resp := request("", list); resp.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: got %d", resp.Code)
	}
	if resp := request("Bearer test-token", list); resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), stepsTool) {
		t.Fatalf("tools/list: %d %s", resp.Code, resp.Body)
	}
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"consultar_passos","arguments":{"data_inicio":"` + yesterday + `","data_fim":"` + today + `"}}}`
	resp := request("Bearer test-token", call)
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `\"steps\":1234`) || !strings.Contains(resp.Body.String(), `\"steps\":null`) {
		t.Fatalf("tools/call: %d %s", resp.Code, resp.Body)
	}
}
