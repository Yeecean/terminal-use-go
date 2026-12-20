package ssh

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const configVersion = 1

var (
	aliasPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	refPattern   = aliasPattern
)

// Config is the validated SSH host configuration. It contains no password
// material; password hosts only retain a reference into a Credentials value.
type Config struct {
	Version int
	Hosts   map[string]Host
}

// Host describes one administrator-configured SSH target.
type Host struct {
	Hostname                   string
	SSHConfigAlias             string
	Port                       int
	Username                   string
	KnownHostsFile             string
	Auth                       Auth
	ConnectTimeoutSeconds      int
	AuthTimeoutSeconds         int
	ServerAliveIntervalSeconds int
	ServerAliveCountMax        int
}

// Auth is one of password, key, agent, or interactive. Password itself is
// never stored here, only its credentials-file reference.
type Auth struct {
	Type         string
	PasswordRef  string
	Automatic    bool
	IdentityFile string
}

type rawConfig struct {
	Version *int                       `json:"version"`
	Hosts   map[string]json.RawMessage `json:"hosts"`
}

type rawHost struct {
	Hostname                   *string         `json:"hostname"`
	SSHConfigAlias             *string         `json:"ssh_config_alias"`
	Port                       *int            `json:"port"`
	Username                   *string         `json:"username"`
	KnownHostsFile             *string         `json:"known_hosts_file"`
	Auth                       json.RawMessage `json:"auth"`
	ConnectTimeoutSeconds      *int            `json:"connect_timeout_seconds"`
	AuthTimeoutSeconds         *int            `json:"auth_timeout_seconds"`
	ServerAliveIntervalSeconds *int            `json:"server_alive_interval_seconds"`
	ServerAliveCountMax        *int            `json:"server_alive_count_max"`
}

// ParseConfig strictly parses a version 1 SSH configuration.
func ParseConfig(data []byte) (*Config, error) {
	if err := validateJSON(data); err != nil {
		return nil, fmt.Errorf("ssh config JSON: %w", err)
	}
	var raw rawConfig
	if err := decodeStrict(data, &raw); err != nil {
		return nil, fmt.Errorf("ssh config: %w", err)
	}
	if raw.Version == nil || *raw.Version != configVersion {
		return nil, fmt.Errorf("ssh config version must be %d", configVersion)
	}
	if len(raw.Hosts) == 0 {
		return nil, errors.New("ssh config hosts must contain at least one host")
	}

	config := &Config{Version: configVersion, Hosts: make(map[string]Host, len(raw.Hosts))}
	for alias, message := range raw.Hosts {
		if err := validateAlias(alias, "host alias"); err != nil {
			return nil, err
		}
		host, err := parseHost(message)
		if err != nil {
			return nil, fmt.Errorf("host %q: %w", alias, err)
		}
		config.Hosts[alias] = host
	}
	return config, nil
}

// LoadConfig reads and strictly validates an SSH configuration file. The file
// itself is not treated as a credential and is therefore not permission
// checked here; credential-file checks happen in LoadCredentials.
func LoadConfig(path string) (*Config, error) {
	if err := validateAbsolutePath(path, "ssh config path"); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ssh config: %w", err)
	}
	return ParseConfig(data)
}

func parseHost(data []byte) (Host, error) {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return Host{}, errors.New("host must be an object")
	}
	var raw rawHost
	if err := decodeStrict(data, &raw); err != nil {
		return Host{}, fmt.Errorf("invalid host object: %w", err)
	}
	if raw.KnownHostsFile == nil {
		return Host{}, errors.New("known_hosts_file is required")
	}
	if err := validateAbsolutePath(*raw.KnownHostsFile, "known_hosts_file"); err != nil {
		return Host{}, err
	}
	if len(raw.Auth) == 0 || bytes.Equal(bytes.TrimSpace(raw.Auth), []byte("null")) {
		return Host{}, errors.New("auth is required")
	}
	auth, err := parseAuth(raw.Auth)
	if err != nil {
		return Host{}, err
	}

	direct := raw.Hostname != nil || raw.Username != nil || raw.Port != nil
	alias := raw.SSHConfigAlias != nil
	if direct == alias {
		return Host{}, errors.New("host must specify either hostname and username, or ssh_config_alias")
	}
	if direct && (raw.Hostname == nil || raw.Username == nil) {
		return Host{}, errors.New("hostname and username are both required for a direct target")
	}
	if alias && (raw.Hostname != nil || raw.Username != nil || raw.Port != nil) {
		return Host{}, errors.New("ssh_config_alias cannot be mixed with hostname, username, or port")
	}

	host := Host{
		KnownHostsFile:             *raw.KnownHostsFile,
		Auth:                       auth,
		Port:                       22,
		ConnectTimeoutSeconds:      20,
		AuthTimeoutSeconds:         60,
		ServerAliveIntervalSeconds: 30,
		ServerAliveCountMax:        3,
	}
	if direct {
		if err := validateHostname(*raw.Hostname); err != nil {
			return Host{}, err
		}
		if err := validateUsername(*raw.Username); err != nil {
			return Host{}, err
		}
		host.Hostname, host.Username = *raw.Hostname, *raw.Username
	} else if err := validateAlias(*raw.SSHConfigAlias, "ssh_config_alias"); err != nil {
		return Host{}, err
	} else {
		host.SSHConfigAlias = *raw.SSHConfigAlias
	}
	if raw.Port != nil {
		if *raw.Port < 1 || *raw.Port > 65535 {
			return Host{}, errors.New("port must be between 1 and 65535")
		}
		host.Port = *raw.Port
	}
	if raw.ConnectTimeoutSeconds != nil {
		if *raw.ConnectTimeoutSeconds < 1 || *raw.ConnectTimeoutSeconds > 300 {
			return Host{}, errors.New("connect_timeout_seconds must be between 1 and 300")
		}
		host.ConnectTimeoutSeconds = *raw.ConnectTimeoutSeconds
	}
	if raw.AuthTimeoutSeconds != nil {
		if *raw.AuthTimeoutSeconds < 1 || *raw.AuthTimeoutSeconds > 600 {
			return Host{}, errors.New("auth_timeout_seconds must be between 1 and 600")
		}
		host.AuthTimeoutSeconds = *raw.AuthTimeoutSeconds
	}
	if raw.ServerAliveIntervalSeconds != nil {
		if *raw.ServerAliveIntervalSeconds < 0 || *raw.ServerAliveIntervalSeconds > 3600 {
			return Host{}, errors.New("server_alive_interval_seconds must be between 0 and 3600")
		}
		host.ServerAliveIntervalSeconds = *raw.ServerAliveIntervalSeconds
	}
	if raw.ServerAliveCountMax != nil {
		if *raw.ServerAliveCountMax < 0 || *raw.ServerAliveCountMax > 10 {
			return Host{}, errors.New("server_alive_count_max must be between 0 and 10")
		}
		host.ServerAliveCountMax = *raw.ServerAliveCountMax
	}
	return host, nil
}

func parseAuth(data []byte) (Auth, error) {
	var fields map[string]json.RawMessage
	if err := decodeStrict(data, &fields); err != nil {
		return Auth{}, fmt.Errorf("invalid auth object: %w", err)
	}
	type authShape struct {
		Type         *string `json:"type"`
		PasswordRef  *string `json:"password_ref"`
		Automatic    *bool   `json:"automatic"`
		IdentityFile *string `json:"identity_file"`
	}
	var shape authShape
	if err := decodeStrict(data, &shape); err != nil {
		return Auth{}, fmt.Errorf("invalid auth object: %w", err)
	}
	if shape.Type == nil {
		return Auth{}, errors.New("auth.type is required")
	}
	auth := Auth{Type: *shape.Type}
	allowed := func(names ...string) error {
		set := make(map[string]bool, len(names))
		for _, name := range names {
			set[name] = true
		}
		for name := range fields {
			if !set[name] {
				return fmt.Errorf("auth field %q is not allowed for type %q", name, auth.Type)
			}
		}
		return nil
	}
	switch auth.Type {
	case "password":
		if err := allowed("type", "password_ref", "automatic"); err != nil {
			return Auth{}, err
		}
		if shape.PasswordRef == nil || shape.Automatic == nil {
			return Auth{}, errors.New("password auth requires password_ref and automatic")
		}
		if err := validateAlias(*shape.PasswordRef, "password_ref"); err != nil {
			return Auth{}, err
		}
		auth.PasswordRef, auth.Automatic = *shape.PasswordRef, *shape.Automatic
	case "key":
		if err := allowed("type", "identity_file"); err != nil {
			return Auth{}, err
		}
		if shape.IdentityFile == nil {
			return Auth{}, errors.New("key auth requires identity_file")
		}
		if err := validateAbsolutePath(*shape.IdentityFile, "identity_file"); err != nil {
			return Auth{}, err
		}
		auth.IdentityFile = *shape.IdentityFile
	case "agent", "interactive":
		if err := allowed("type"); err != nil {
			return Auth{}, err
		}
	default:
		return Auth{}, fmt.Errorf("unsupported auth.type %q", auth.Type)
	}
	return auth, nil
}

func validateAlias(value, field string) error {
	if !aliasPattern.MatchString(value) {
		return fmt.Errorf("%s must match [A-Za-z0-9][A-Za-z0-9._-]{0,63}", field)
	}
	return nil
}

func validateHostname(value string) error {
	if err := validateToken(value, "hostname"); err != nil {
		return err
	}
	if strings.ContainsAny(value, "@/\\;|&$`'\"<>()[{}] ") {
		return errors.New("hostname contains forbidden characters")
	}
	if net.ParseIP(value) == nil {
		if len(value) > 253 || strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") || strings.Contains(value, "..") {
			return errors.New("hostname is not a valid host name")
		}
		for _, label := range strings.Split(value, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return errors.New("hostname is not a valid host name")
			}
			for _, r := range label {
				if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-') {
					return errors.New("hostname is not a valid host name")
				}
			}
		}
	}
	return nil
}

func validateUsername(value string) error {
	if err := validateToken(value, "username"); err != nil {
		return err
	}
	if strings.ContainsAny(value, "@/\\:;|&$`'\"<>()[{}] ") {
		return errors.New("username contains forbidden characters")
	}
	return nil
}

func validateToken(value, field string) error {
	if value == "" || strings.HasPrefix(value, "-") || !utf8.ValidString(value) {
		return fmt.Errorf("%s is invalid", field)
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("%s contains control or whitespace", field)
		}
	}
	return nil
}

func validateAbsolutePath(value, field string) error {
	if err := validateToken(value, field); err != nil {
		return err
	}
	if !filepath.IsAbs(value) {
		return fmt.Errorf("%s must be absolute", field)
	}
	if filepath.Clean(value) != value && value != filepath.Clean(value)+string(filepath.Separator) {
		return fmt.Errorf("%s must be normalized", field)
	}
	return nil
}

func decodeStrict(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

// validateJSON catches duplicate object keys, which encoding/json otherwise
// accepts with last-value-wins semantics.
func validateJSON(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("JSON is not valid UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := validateJSONValue(decoder); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func validateJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch value := token.(type) {
	case json.Delim:
		switch value {
		case '{':
			seen := map[string]struct{}{}
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok {
					return errors.New("object key is not a string")
				}
				if _, exists := seen[name]; exists {
					return fmt.Errorf("duplicate object key %q", name)
				}
				seen[name] = struct{}{}
				if err := validateJSONValue(decoder); err != nil {
					return err
				}
			}
			_, err = decoder.Token()
			return err
		case '[':
			for decoder.More() {
				if err := validateJSONValue(decoder); err != nil {
					return err
				}
			}
			_, err = decoder.Token()
			return err
		}
	}
	return nil
}
