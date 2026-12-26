package ssh

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func testAbsJSONPath(t *testing.T, name string) string {
	t.Helper()
	encoded, err := json.Marshal(filepath.Join(t.TempDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestParseConfigDefaultsAndAuthModes(t *testing.T) {
	knownHosts := testAbsJSONPath(t, "known_hosts")
	identityFile := testAbsJSONPath(t, "id_ed25519")
	config, err := ParseConfig([]byte(`{
		"version":1,
		"hosts":{
			"direct-key":{
				"hostname":"192.0.2.10","username":"operator",
				"known_hosts_file":` + knownHosts + `,
				"auth":{"type":"key","identity_file":` + identityFile + `}
			},
			"alias-agent":{
				"ssh_config_alias":"lab-via-jump",
				"known_hosts_file":` + knownHosts + `,
				"auth":{"type":"agent"}
			},
			"manual":{
				"hostname":"host.example","username":"operator","port":2200,
				"known_hosts_file":` + knownHosts + `,
				"auth":{"type":"interactive"},
				"connect_timeout_seconds":30,"auth_timeout_seconds":90,
				"server_alive_interval_seconds":0,"server_alive_count_max":0
			}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if config.Hosts["direct-key"].Port != 22 || config.Hosts["direct-key"].ConnectTimeoutSeconds != 20 {
		t.Fatalf("unexpected defaults: %#v", config.Hosts["direct-key"])
	}
	if config.Hosts["alias-agent"].SSHConfigAlias != "lab-via-jump" {
		t.Fatal("alias target was not retained")
	}
	if config.Hosts["manual"].ServerAliveCountMax != 0 {
		t.Fatal("explicit zero was not retained")
	}
}

func TestParseConfigRejectsStrictSchemaViolations(t *testing.T) {
	knownHosts := testAbsJSONPath(t, "known_hosts")
	base := `{"version":1,"hosts":{"lab":{"hostname":"host.example","username":"u","known_hosts_file":` + knownHosts + `,"auth":{"type":"interactive"}}}}`
	cases := map[string]string{
		"duplicate key":         strings.Replace(base, `"hostname":"host.example"`, `"hostname":"host.example","hostname":"other.example"`, 1),
		"unknown field":         strings.Replace(base, `"auth":{"type":"interactive"}`, `"auth":{"type":"interactive","extra":true}`, 1),
		"mixed target":          strings.Replace(base, `"hostname":"host.example"`, `"hostname":"host.example","ssh_config_alias":"lab"`, 1),
		"missing username":      strings.Replace(base, `"username":"u",`, "", 1),
		"bad port":              strings.Replace(base, `"known_hosts_file"`, `"port":0,"known_hosts_file"`, 1),
		"bad timeout":           strings.Replace(base, `"known_hosts_file"`, `"connect_timeout_seconds":301,"known_hosts_file"`, 1),
		"bad alias":             strings.Replace(base, `"lab"`, `"-lab"`, 1),
		"bad host injection":    strings.Replace(base, `"host.example"`, `"host.example;id"`, 1),
		"password missing gate": strings.Replace(base, `"auth":{"type":"interactive"}`, `"auth":{"type":"password","password_ref":"lab"}`, 1),
		"key missing path":      strings.Replace(base, `"auth":{"type":"interactive"}`, `"auth":{"type":"key"}`, 1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseConfig([]byte(input)); err == nil {
				t.Fatal("expected schema error")
			}
		})
	}
}

func TestParseConfigRejectsInvalidJSONAndFields(t *testing.T) {
	cases := []string{
		`{"version":1,"hosts":{"lab":{"hostname":"host","username":"u","known_hosts_file":"/k","auth":{"type":"agent"}}}} trailing`,
		`{"version":1,"hosts":{"lab":{"hostname":"host","username":"u","known_hosts_file":"/k","auth":{"type":"password","password_ref":"lab","automatic":true,"type":"agent"}}}}`,
		`{"version":2,"hosts":{"lab":{"hostname":"host","username":"u","known_hosts_file":"/k","auth":{"type":"agent"}}}}`,
		`{"version":1,"hosts":{}}`,
	}
	for _, input := range cases {
		if _, err := ParseConfig([]byte(input)); err == nil {
			t.Fatalf("expected error for %s", input)
		}
	}
}
