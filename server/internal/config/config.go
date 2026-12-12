// Package config reads the server settings from environment variables.
// Nothing here is a literal domain or path: every value comes from PCS_*.
package config

import (
	"fmt"
	"time"
	"strconv"
	"strings"
)

// Config holds every deployment setting of pcserver.
type Config struct {
	Domain         string
	DataDir        string
	HTTPSAddr      string
	HTTPAddr       string
	TLSMode        string // autocert | files | proxy | dev
	TunnelPath     string
	Origin         string
	DeviceIdleDays int
	LogLevel       string
	CertFile       string // PCS_TLS_CERT, TLSMode "files"
	KeyFile        string // PCS_TLS_KEY, TLSMode "files"
	// Location is the time zone for "today" in queue rules (PCS_TZ, default Local).
	Location *time.Location
}

// DefaultTunnelPath is the tunnel route when PCS_TUNNEL_PATH is not set.
const DefaultTunnelPath = "/tunnel"

// FromEnv builds a Config from getenv (os.Getenv in production).
func FromEnv(getenv func(string) string) (Config, error) {
	get := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	c := Config{
		Domain:     get("PCS_DOMAIN", ""),
		DataDir:    get("PCS_DATA_DIR", ""),
		HTTPSAddr:  get("PCS_HTTPS_ADDR", ":443"),
		HTTPAddr:   get("PCS_HTTP_ADDR", ":80"),
		TLSMode:    get("PCS_TLS_MODE", "autocert"),
		TunnelPath: get("PCS_TUNNEL_PATH", DefaultTunnelPath),
		LogLevel:   get("PCS_LOG_LEVEL", "info"),
		CertFile:   get("PCS_TLS_CERT", ""),
		KeyFile:    get("PCS_TLS_KEY", ""),
	}
	if c.Domain == "" {
		return Config{}, fmt.Errorf("PCS_DOMAIN is required")
	}
	if c.DataDir == "" {
		return Config{}, fmt.Errorf("PCS_DATA_DIR is required")
	}
	switch c.TLSMode {
	case "autocert", "files", "proxy", "dev":
	default:
		return Config{}, fmt.Errorf("PCS_TLS_MODE %q must be autocert, files, proxy or dev", c.TLSMode)
	}
	if !strings.HasPrefix(c.TunnelPath, "/") {
		return Config{}, fmt.Errorf("PCS_TUNNEL_PATH must start with /")
	}
	if c.TLSMode == "files" && (c.CertFile == "" || c.KeyFile == "") {
		return Config{}, fmt.Errorf("PCS_TLS_CERT and PCS_TLS_KEY are required when PCS_TLS_MODE=files")
	}
	c.DeviceIdleDays = 180
	if v := strings.TrimSpace(getenv("PCS_DEVICE_IDLE_DAYS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("PCS_DEVICE_IDLE_DAYS %q must be a positive number", v)
		}
		c.DeviceIdleDays = n
	}
	c.Location = time.Local
	if v := strings.TrimSpace(getenv("PCS_TZ")); v != "" && !strings.EqualFold(v, "local") {
		loc, err := time.LoadLocation(v)
		if err != nil {
			return Config{}, fmt.Errorf("PCS_TZ %q is not a time zone: %v", v, err)
		}
		c.Location = loc
	}
	c.Origin = strings.TrimRight(get("PCS_ORIGIN", "https://"+c.Domain), "/")
	return c, nil
}
