package config

import "testing"

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigDefaults(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"PCS_DOMAIN": "pc.example.com", "PCS_DATA_DIR": "/x"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPSAddr != ":443" || c.HTTPAddr != ":80" || c.TLSMode != "autocert" || c.TunnelPath != "/tunnel" ||
		c.Origin != "https://pc.example.com" || c.DeviceIdleDays != 180 || c.LogLevel != "info" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestConfigRequiresDomainAndDataDir(t *testing.T) {
	if _, err := FromEnv(env(map[string]string{"PCS_DATA_DIR": "/x"})); err == nil || !contains(err.Error(), "PCS_DOMAIN") {
		t.Fatalf("want PCS_DOMAIN error, got %v", err)
	}
	if _, err := FromEnv(env(map[string]string{"PCS_DOMAIN": "d"})); err == nil || !contains(err.Error(), "PCS_DATA_DIR") {
		t.Fatalf("want PCS_DATA_DIR error, got %v", err)
	}
}

func TestConfigOverridesAndValidation(t *testing.T) {
	base := map[string]string{"PCS_DOMAIN": "localhost", "PCS_DATA_DIR": "/x"}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range base {
			m[a] = b
		}
		m[k] = v
		return m
	}
	c, err := FromEnv(env(with("PCS_ORIGIN", "http://localhost:8443/")))
	if err != nil || c.Origin != "http://localhost:8443" {
		t.Fatalf("origin override: %v %+v", err, c)
	}
	for _, bad := range []map[string]string{
		with("PCS_TLS_MODE", "weird"), with("PCS_TUNNEL_PATH", "tunnel"),
		with("PCS_DEVICE_IDLE_DAYS", "0"), with("PCS_TLS_MODE", "files"),
	} {
		if _, err := FromEnv(env(bad)); err == nil {
			t.Fatalf("expected error for %v", bad)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestConfigTZ(t *testing.T) {
	env := map[string]string{"PCS_DOMAIN": "pc.example.com", "PCS_DATA_DIR": "/x"}
	get := func(k string) string { return env[k] }
	c, err := FromEnv(get)
	if err != nil || c.Location == nil {
		t.Fatalf("default: %v", err)
	}
	env["PCS_TZ"] = "UTC"
	if c, err = FromEnv(get); err != nil || c.Location.String() != "UTC" {
		t.Fatalf("UTC: %v", err)
	}
	env["PCS_TZ"] = "Not/AZone"
	if _, err = FromEnv(get); err == nil {
		t.Fatal("bad zone must fail")
	}
}
