package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is everything Moth reads from the environment.
type Config struct {
	Addr             string
	DataDir          string
	InboxEmail       string
	OwnerName        string
	PublicURL        string
	Mock             bool
	Demo             bool
	VerifyWebhook    bool
	WebhookSecret    string
	TickSecret       string
	AgentMailBase    string
	AgentMailInboxID string
	AgentMailKey     string
	JevBase          string
	JevKey           string
	JevModel         string
	OllamaBase       string
	OllamaModel      string
	StaleAfter       time.Duration
	NudgeEvery       time.Duration
	InventoryRadius  float64
	RoadRadius       float64
}

// Load reads an optional .env file and then the process environment.
// Existing environment variables win over the file.
func Load(envPath string) (Config, error) {
	if envPath != "" {
		_ = loadEnvFile(envPath)
	}
	c := Config{
		Addr:             ":" + getenv("PORT", "8080"),
		DataDir:          getenv("DATA_DIR", "./data"),
		InboxEmail:       getenv("MOTH_INBOX_EMAIL", "moth@example.com"),
		OwnerName:        strings.TrimSpace(os.Getenv("MOTH_OWNER_NAME")),
		PublicURL:        strings.TrimRight(os.Getenv("MOTH_PUBLIC_URL"), "/"),
		WebhookSecret:    os.Getenv("AGENTMAIL_WEBHOOK_SECRET"),
		TickSecret:       os.Getenv("MOTH_TICK_SECRET"),
		AgentMailBase:    strings.TrimRight(os.Getenv("AGENTMAIL_BASE_URL"), "/"),
		AgentMailInboxID: os.Getenv("AGENTMAIL_INBOX_ID"),
		AgentMailKey:     os.Getenv("AGENTMAIL_API_KEY"),
		JevBase:          strings.TrimRight(os.Getenv("JEV_BASE_URL"), "/"),
		JevKey:           os.Getenv("TYPESAFE_API_KEY"),
		JevModel:         getenv("JEV_MODEL", "jev-latest"),
		OllamaBase:       strings.TrimRight(os.Getenv("OLLAMA_BASE_URL"), "/"),
		OllamaModel:      os.Getenv("OLLAMA_MODEL"),
		StaleAfter:       dur("STALE_AFTER", 72*time.Hour),
		NudgeEvery:       dur("NUDGE_EVERY", 24*time.Hour),
		InventoryRadius:  flt("INVENTORY_RADIUS_M", 40),
		RoadRadius:       flt("ROAD_RADIUS_M", 40),
	}
	if v := os.Getenv("ADDR"); v != "" {
		c.Addr = v
	}
	mockSet := os.Getenv("MOTH_MOCK")
	switch strings.ToLower(mockSet) {
	case "1", "true", "yes":
		c.Mock = true
	case "0", "false", "no":
		c.Mock = false
	default:
		c.Mock = c.JevBase == "" && c.OllamaBase == ""
	}
	// Demo controls fake agency mail, so a deploy that forgets the variable must behave like production.
	switch strings.ToLower(os.Getenv("MOTH_DEMO")) {
	case "1", "true", "yes":
		c.Demo = true
	default:
		c.Demo = false
	}
	switch strings.ToLower(os.Getenv("AGENTMAIL_VERIFY")) {
	case "0", "false", "no":
		c.VerifyWebhook = false
	case "1", "true", "yes":
		c.VerifyWebhook = true
	default:
		c.VerifyWebhook = c.WebhookSecret != ""
	}
	return c, nil
}

func getenv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func dur(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

func flt(key string, fallback float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fallback
	}
	return n
}

func loadEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		if key == "" || os.Getenv(key) != "" {
			continue
		}
		_ = os.Setenv(key, val)
	}
	return sc.Err()
}
