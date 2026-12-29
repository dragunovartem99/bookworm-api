// Package config reads process configuration from environment variables.
package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

const minSecretLength = 32

type Config struct {
	Addr           string
	DBPath         string
	AllowedOrigins []string
	SessionSecret  []byte
	LichessURL     string
}

func Load() (Config, error) {
	var missing []string
	required := func(key string) string {
		value := strings.TrimSpace(os.Getenv(key))
		if value == "" {
			missing = append(missing, key)
		}
		return value
	}

	port := required("PORT")
	dbPath := required("DB_PATH")
	origin := required("ALLOWED_ORIGIN")
	secret := required("SESSION_SECRET")
	lichessURL := strings.TrimRight(strings.TrimSpace(os.Getenv("LICHESS_URL")), "/")
	if lichessURL == "" {
		lichessURL = "https://lichess.org"
	}

	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing environment variables: %s", strings.Join(missing, ", "))
	}

	portNumber, err := strconv.ParseUint(port, 10, 16)
	if err != nil || portNumber == 0 {
		return Config{}, fmt.Errorf("PORT must be a port number between 1 and 65535, got %q", port)
	}
	if len(secret) < minSecretLength {
		return Config{}, fmt.Errorf("SESSION_SECRET must be at least %d characters", minSecretLength)
	}

	origins := make([]string, 0)
	for part := range strings.SplitSeq(origin, ",") {
		if value := strings.TrimSpace(part); value != "" {
			origins = append(origins, value)
		}
	}
	if len(origins) == 0 {
		return Config{}, fmt.Errorf("ALLOWED_ORIGIN lists no origins")
	}

	return Config{
		Addr:           net.JoinHostPort("", port),
		DBPath:         dbPath,
		AllowedOrigins: origins,
		SessionSecret:  []byte(secret),
		LichessURL:     lichessURL,
	}, nil
}
