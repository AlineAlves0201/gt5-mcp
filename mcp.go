package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

const stepsTool = "consultar_passos"

type stepsCache struct {
	Timezone string           `json:"timezone"`
	SyncedAt time.Time        `json:"synced_at"`
	Days     map[string]int64 `json:"days"`
}

func readSteps(path string) (stepsCache, error) {
	var cache stepsCache
	body, err := os.ReadFile(path)
	if err != nil {
		return cache, err
	}
	err = json.Unmarshal(body, &cache)
	return cache, err
}

func saveSteps(path string, days map[string]int64, now time.Time) error {
	cache, err := readSteps(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if cache.Days == nil || cache.Timezone != now.Location().String() {
		cache.Days = make(map[string]int64)
	}
	cache.Timezone = now.Location().String()
	cache.SyncedAt = now.UTC()
	for date, steps := range days {
		cache.Days[date] = steps
	}
	cutoff := now.AddDate(0, 0, -89).Format(time.DateOnly)
	for date := range cache.Days {
		if date < cutoff {
			delete(cache.Days, date)
		}
	}
	return writeJSON(path, cache)
}

type rpcRequest struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func startMCP(path, secret string, location *time.Location) error {
	listener, err := net.Listen("tcp", ":8080")
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler: mcpHandler(path, secret, location), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second,
	}
	go server.Serve(listener)
	return nil
}

func supportedVersion(version string) bool {
	switch version {
	case "2025-03-26", "2025-06-18", "2025-11-25":
		return true
	}
	return false
}

func mcpHandler(path, secret string, location *time.Location) http.Handler {
	expected := sha256.Sum256([]byte("Bearer " + secret))
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Origin") != "" {
			http.Error(w, "Origem não permitida", http.StatusForbidden)
			return
		}
		presented := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if subtle.ConstantTimeCompare(expected[:], presented[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "Autorização necessária", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if version := r.Header.Get("MCP-Protocol-Version"); version != "" && !supportedVersion(version) {
			http.Error(w, "Versão MCP não suportada", http.StatusBadRequest)
			return
		}
		var req rpcRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		if err := decoder.Decode(&req); err != nil || decoder.Decode(new(any)) != io.EOF ||
			req.Version != "2.0" || req.Method == "" {
			http.Error(w, "Requisição JSON-RPC inválida", http.StatusBadRequest)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		fail := func(code int, message string) {
			reply["error"] = map[string]any{"code": code, "message": message}
		}
		switch req.Method {
		case "initialize":
			var params struct {
				Version string `json:"protocolVersion"`
			}
			if json.Unmarshal(req.Params, &params) != nil || params.Version == "" {
				fail(-32602, "protocolVersion é obrigatório")
				break
			}
			if !supportedVersion(params.Version) {
				params.Version = "2025-11-25"
			}
			reply["result"] = map[string]any{
				"protocolVersion": params.Version,
				"capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]string{"name": "huawei-health", "version": "1.1.0"},
			}
		case "ping":
			reply["result"] = map[string]any{}
		case "tools/list":
			dateSchema := map[string]string{"type": "string", "format": "date"}
			reply["result"] = map[string]any{"tools": []any{map[string]any{
				"name": stepsTool,
				"description": "Consulta passos diários sincronizados com Huawei Health. Sem datas, retorna os últimos sete dias. Datas sem registros têm steps nulo. O dia atual é parcial.",
				"inputSchema": map[string]any{
					"type": "object", "additionalProperties": false,
					"properties": map[string]any{"data_inicio": dateSchema, "data_fim": dateSchema},
				},
				"annotations": map[string]bool{"readOnlyHint": true},
			}}}
		case "tools/call":
			var params struct {
				Name string `json:"name"`
				Arguments struct {
					Start string `json:"data_inicio"`
					End string `json:"data_fim"`
				} `json:"arguments"`
			}
			if json.Unmarshal(req.Params, &params) != nil || params.Name != stepsTool {
				fail(-32602, "Ferramenta ou argumentos inválidos")
				break
			}
			body, err := stepsForPeriod(path, time.Now().In(location), params.Arguments.Start, params.Arguments.End)
			result := map[string]any{}
			message := string(body)
			if err != nil {
				result["isError"] = true
				message = err.Error()
			}
			result["content"] = []map[string]string{{"type": "text", "text": message}}
			reply["result"] = result
		default:
			fail(-32601, "Método desconhecido")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(reply)
	})
	return mux
}

func stepsForPeriod(path string, now time.Time, startText, endText string) ([]byte, error) {
	location := now.Location()
	today, _ := time.ParseInLocation(time.DateOnly, now.Format(time.DateOnly), location)
	end := today
	var err error
	if endText != "" {
		end, err = time.ParseInLocation(time.DateOnly, endText, location)
		if err != nil {
			return nil, errors.New("data_fim deve estar no formato AAAA-MM-DD")
		}
	}
	start := end.AddDate(0, 0, -6)
	if startText != "" {
		start, err = time.ParseInLocation(time.DateOnly, startText, location)
		if err != nil {
			return nil, errors.New("data_inicio deve estar no formato AAAA-MM-DD")
		}
	}
	if end.After(today) || end.Before(start) || end.After(start.AddDate(0, 0, 30)) {
		return nil, errors.New("Informe um período de até 31 dias que termine hoje ou antes")
	}
	cache, err := readSteps(path)
	if errors.Is(err, os.ErrNotExist) || (err == nil && cache.Timezone != location.String()) {
		return nil, errors.New("Ainda não há uma sincronização para o fuso configurado")
	}
	if err != nil {
		return nil, errors.New("Não foi possível ler os dados sincronizados")
	}
	type daily struct {
		Date string `json:"date"`
		Steps *int64 `json:"steps"`
		Partial bool `json:"partial"`
	}
	var days []daily
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		row := daily{Date: date, Partial: day.Equal(today)}
		if count, exists := cache.Days[date]; exists {
			row.Steps = &count
		}
		days = append(days, row)
	}
	return json.Marshal(map[string]any{"timezone": cache.Timezone, "synced_at": cache.SyncedAt, "days": days})
}
