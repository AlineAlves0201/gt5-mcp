package main

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

const (
	oauth = "https://oauth-login.cloud.huawei.com/oauth2/v3/"
	stepsAPI = "https://health-api.cloud.huawei.com/healthkit/v2/sampleSet:dailyPolymerize"
)

var client = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type token struct {
	Access string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int `json:"expires_in"`
}

type event struct {
	ID string `json:"id"`
	Type string `json:"type"`
	Date string `json:"date"`
	Timezone string `json:"timezone"`
	Steps int64 `json:"steps"`
}

type checkpoint struct {
	Steps int64
	Revision int
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func writeJSON(path string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(body)
	err = errors.Join(writeErr, temp.Sync(), temp.Close())
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func post(endpoint, service, contentType string, body io.Reader, headers map[string]string, result any) error {
	req, err := http.NewRequest(http.MethodPost, endpoint, body)
	if err != nil {
		return fmt.Errorf("%s: URL inválida", service)
	}
	req.Header.Set("Content-Type", contentType)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: falha de conexão", service)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("%s: HTTP %d", service, res.StatusCode)
	}
	if result != nil {
		if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(result); err != nil {
			return fmt.Errorf("%s: resposta JSON inválida", service)
		}
	}
	return nil
}

func getToken(form url.Values, path, previousRefresh string) (token, error) {
	form.Set("client_id", os.Getenv("HUAWEI_CLIENT_ID"))
	form.Set("client_secret", os.Getenv("HUAWEI_CLIENT_SECRET"))
	var next token
	err := post(oauth+"token", "Huawei OAuth", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), nil, &next)
	if err != nil {
		return token{}, err
	}
	if next.Refresh == "" {
		next.Refresh = previousRefresh
	}
	if next.Access == "" || next.Refresh == "" || next.Expires <= 0 {
		return token{}, errors.New("Huawei OAuth: resposta sem tokens válidos")
	}
	if next.Refresh != previousRefresh {
		if err := writeJSON(path, next.Refresh); err != nil {
			return token{}, fmt.Errorf("salvar token: %w", err)
		}
	}
	return next, nil
}

func authorize(path string) error {
	redirect := os.Getenv("HUAWEI_REDIRECT_URI")
	callback, err := url.Parse(redirect)
	if err != nil || callback.Scheme != "https" || callback.Host == "" || callback.RawQuery != "" || callback.Fragment != "" {
		return errors.New("configure HUAWEI_REDIRECT_URI com uma URL HTTPS sem query nem fragmento")
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	state := hex.EncodeToString(nonce)
	query := url.Values{
		"response_type": {"code"}, "client_id": {os.Getenv("HUAWEI_CLIENT_ID")},
		"redirect_uri": {redirect}, "state": {state}, "access_type": {"offline"},
		"scope": {env("HUAWEI_SCOPE", "https://www.huawei.com/healthkit/extend/sport.read")},
	}
	fmt.Println("Abra no navegador e autorize com seu HUAWEI ID:")
	fmt.Println(oauth+"authorize?"+query.Encode())
	fmt.Println("Cole a URL completa para a qual o navegador redirecionou:")
	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() {
		return errors.New("URL de retorno ausente")
	}
	returned, err := url.Parse(strings.TrimSpace(input.Text()))
	if err != nil || returned.Scheme != callback.Scheme || returned.Host != callback.Host || returned.Path != callback.Path {
		return errors.New("URL de retorno não corresponde ao callback")
	}
	params := returned.Query()
	if params.Get("state") != state || params.Get("code") == "" {
		return errors.New("callback sem código ou com state inválido")
	}
	_, err = getToken(url.Values{"grant_type": {"authorization_code"}, "code": {params.Get("code")}, "redirect_uri": {redirect}}, path, "")
	return err
}

type stepsResponse struct {
	Groups []struct {
		Start int64 `json:"startTime"`
		Sets []struct {
			Points []struct {
				Type string `json:"dataTypeName"`
				Values []struct {
					Name string `json:"fieldName"`
					Integer *int64 `json:"integerValue"`
				} `json:"value"`
			} `json:"samplePoints"`
		} `json:"sampleSet"`
	} `json:"group"`
}

func querySteps(access string, now time.Time) (map[string]int64, error) {
	body, err := json.Marshal(map[string]any{
		"dataTypes": []string{"com.huawei.continuous.steps.delta"},
		"startDay": now.AddDate(0, 0, -2).Format("20060102"),
		"endDay": now.Format("20060102"), "timeZone": now.Format("-0700"),
	})
	if err != nil {
		return nil, err
	}
	var reply stepsResponse
	err = post(stepsAPI, "Huawei passos", "application/json", bytes.NewReader(body), map[string]string{
		"Authorization": "Bearer "+access, "x-client-id": os.Getenv("HUAWEI_CLIENT_ID"),
	}, &reply)
	if err != nil {
		return nil, err
	}
	return dailySteps(reply, now.Location())
}

func dailySteps(reply stepsResponse, location *time.Location) (map[string]int64, error) {
	days := make(map[string]int64)
	for _, group := range reply.Groups {
		day := time.UnixMilli(group.Start).In(location).Format(time.DateOnly)
		for _, set := range group.Sets {
			for _, point := range set.Points {
				if point.Type != "com.huawei.continuous.steps.total" {
					continue
				}
				for _, value := range point.Values {
					if value.Name != "steps" || value.Integer == nil {
						continue
					}
					if prior, exists := days[day]; exists && prior != *value.Integer {
						return nil, errors.New("Huawei retornou totais conflitantes para "+day)
					}
					days[day] = *value.Integer
				}
			}
		}
	}
	return days, nil
}

func deliver(e event) error {
	var payload any = e
	headers := map[string]string{"Idempotency-Key": e.ID}
	format := env("WEBHOOK_FORMAT", "generic")
	if value := os.Getenv("WEBHOOK_BEARER_TOKEN"); value != "" && format != "nightly-openbot" {
		headers["Authorization"] = "Bearer "+value
	}
	if format == "nightly-openbot" {
		payload = struct {
			Type string `json:"type"`
			Data event `json:"data"`
		}{e.Type, e}
	}
	if format == "meetopenbot" {
		prefix := "Huawei Health"
		if e.Type == "huawei.steps.demo" {
			prefix = "Teste com dados fictícios do Huawei Health"
		}
		payload = map[string]any{
			"type": "agent:invoke",
			"data": map[string]string{"role": "user", "content": fmt.Sprintf(
				"%s: %d passos em %s (%s). ID do evento %s.", prefix, e.Steps, e.Date, e.Timezone, e.ID)},
		}
		for key, name := range map[string]string{"agentId": "OPENBOT_AGENT_ID", "channelId": "OPENBOT_CHANNEL_ID", "threadId": "OPENBOT_THREAD_ID"} {
			if value := os.Getenv(name); value != "" {
				headers[key] = value
			}
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if format == "nightly-openbot" {
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(os.Getenv("OPENBOT_WEBHOOK_SECRET")))
		io.WriteString(mac, stamp+"."+e.ID+".")
		mac.Write(body)
		headers["X-OpenBot-Timestamp"] = stamp
		headers["X-OpenBot-Delivery-Id"] = e.ID
		headers["X-OpenBot-Signature"] = "sha256="+hex.EncodeToString(mac.Sum(nil))
	}
	return post(os.Getenv("WEBHOOK_URL"), "webhook", "application/json", bytes.NewReader(body), headers, nil)
}

func run() error {
	dir := env("STATE_DIR", "/data")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tokenPath := filepath.Join(dir, "refresh.json")
	mode := ""
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	if mode != "demo" && (os.Getenv("HUAWEI_CLIENT_ID") == "" || os.Getenv("HUAWEI_CLIENT_SECRET") == "") {
		return errors.New("configure HUAWEI_CLIENT_ID e HUAWEI_CLIENT_SECRET")
	}
	if mode == "authorize" {
		return authorize(tokenPath)
	}
	if mode != "" && mode != "demo" {
		return errors.New("comando desconhecido")
	}
	webhookEnabled := os.Getenv("WEBHOOK_URL") != ""
	if webhookEnabled || mode == "demo" {
		target, err := url.Parse(os.Getenv("WEBHOOK_URL"))
		if err != nil || target.Hostname() == "" || target.User != nil || (target.Scheme != "http" && target.Scheme != "https") {
			return errors.New("configure WEBHOOK_URL com uma URL HTTP ou HTTPS")
		}
	}
	switch env("WEBHOOK_FORMAT", "generic") {
	case "generic", "meetopenbot":
	case "nightly-openbot":
		if webhookEnabled && os.Getenv("OPENBOT_WEBHOOK_SECRET") == "" {
			return errors.New("configure OPENBOT_WEBHOOK_SECRET com o segredo da rotina")
		}
	default:
		return errors.New("WEBHOOK_FORMAT deve ser generic, meetopenbot ou nightly-openbot")
	}
	location, err := time.LoadLocation(env("HEALTH_TIMEZONE", "America/Sao_Paulo"))
	if err != nil {
		return err
	}
	if mode == "demo" {
		nonce := make([]byte, 16)
		if _, err := rand.Read(nonce); err != nil {
			return err
		}
		return deliver(event{hex.EncodeToString(nonce), "huawei.steps.demo", time.Now().In(location).Format(time.DateOnly), location.String(), 1234})
	}
	interval, err := time.ParseDuration(env("POLL_INTERVAL", "1h"))
	if err != nil || interval < time.Minute {
		return errors.New("POLL_INTERVAL deve ser de pelo menos 1m")
	}
	refreshBytes, err := os.ReadFile(tokenPath)
	if err != nil {
		return errors.New("execute authorize primeiro")
	}
	var refresh string
	if err := json.Unmarshal(refreshBytes, &refresh); err != nil || refresh == "" {
		return errors.New("token armazenado inválido")
	}
	path := filepath.Join(dir, "delivered.json")
	delivered := make(map[string]checkpoint)
	if body, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(body, &delivered); err != nil || delivered == nil {
			return errors.New("histórico de entrega inválido")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cachePath := filepath.Join(dir, "steps.json")
	if secret := os.Getenv("MCP_TOKEN"); secret != "" {
		if len(secret) < 32 {
			return errors.New("MCP_TOKEN precisa de pelo menos 32 caracteres")
		}
		if err := startMCP(cachePath, secret, location); err != nil {
			return err
		}
	} else if !webhookEnabled {
		return errors.New("configure WEBHOOK_URL ou MCP_TOKEN")
	}
	var current token
	var expiresAt time.Time
	poll := func() error {
		if time.Until(expiresAt) < 30*time.Second {
			next, err := getToken(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}, tokenPath, refresh)
			if err != nil {
				return err
			}
			current, refresh = next, next.Refresh
			expiresAt = time.Now().Add(time.Duration(next.Expires)*time.Second)
		}
		now := time.Now().In(location)
		days, err := querySteps(current.Access, now)
		if err != nil {
			return err
		}
		if err := saveSteps(cachePath, days, now); err != nil {
			return err
		}
		if !webhookEnabled {
			return nil
		}
		var failures error
		for day, total := range days {
			key := location.String()+"/"+day
			prior, exists := delivered[key]
			if exists && prior.Steps == total {
				continue
			}
			next := checkpoint{total, prior.Revision + 1}
			hash := sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%d", key, next.Revision, total)))
			e := event{hex.EncodeToString(hash[:]), "huawei.steps.updated", day, location.String(), total}
			if err := deliver(e); err != nil {
				failures = errors.Join(failures, err)
				continue
			}
			delivered[key] = next
			if err := writeJSON(path, delivered); err != nil {
				if exists {
					delivered[key] = prior
				} else {
					delete(delivered, key)
				}
				return fmt.Errorf("webhook aceito, mas estado não pôde ser salvo: %w", err)
			}
		}
		return failures
	}
	for {
		if err := poll(); err != nil {
			log.Print(err)
		}
		time.Sleep(interval)
	}
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
