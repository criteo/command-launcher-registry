package config

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/spf13/viper"

	"github.com/criteo/command-launcher-registry/internal/branding"
	"github.com/criteo/command-launcher-registry/internal/principal"
	"github.com/criteo/command-launcher-registry/internal/storage"
)

// Config holds all configuration for the server
type Config struct {
	Server  ServerConfig  `mapstructure:"server"`
	Storage StorageConfig `mapstructure:"storage"`
	Auth    AuthConfig    `mapstructure:"auth"`
	Logging LoggingConfig `mapstructure:"logging"`

	// Admins lists the server admins (ADR 0001): usernames or groups, parsed
	// from the "admins" setting (comma- and/or whitespace-separated). A
	// non-empty list turns role enforcement on unless auth type is "none";
	// see RolesEnforced.
	Admins []string `mapstructure:"-"`

	// RequireMaintainers, when true, makes the server reject a package
	// create with missing or empty maintainers and a package PUT that sets
	// maintainers to []. Independent of Admins; off by default.
	RequireMaintainers bool `mapstructure:"require_maintainers"`

	// TrustedProxies lists the networks of the reverse proxies and load
	// balancers in front of the server, parsed from the "trusted_proxies"
	// setting (CIDRs or bare IPs, comma- and/or whitespace-separated; a bare
	// IP is a single-address network). The rate limiter reads
	// X-Forwarded-For and X-Real-IP only on connections from these networks.
	// Empty by default: forwarded headers are ignored.
	TrustedProxies []netip.Prefix `mapstructure:"-"`
}

// ServerConfig holds server-specific configuration
type ServerConfig struct {
	Port int    `mapstructure:"port"`
	Host string `mapstructure:"host"`
}

// StorageConfig holds storage configuration (URI-based)
type StorageConfig struct {
	URI   string `mapstructure:"uri"`   // Storage URI (e.g., file://./data/registry.json)
	Token string `mapstructure:"token"` // Opaque token for storage authentication
}

// AuthConfig holds authentication configuration
type AuthConfig struct {
	Type      string          `mapstructure:"type"`       // none | basic | custom_jwt | ldap
	UsersFile string          `mapstructure:"users_file"` // for basic auth
	LDAP      LDAPConfig      `mapstructure:"ldap"`       // for LDAP auth
	CustomJWT CustomJWTConfig `mapstructure:"custom_jwt"` // for custom_jwt auth
}

// CustomJWTConfig holds custom JWT authentication configuration
type CustomJWTConfig struct {
	Script        string `mapstructure:"script"`         // Path to script that validates JWT and returns groups
	RequiredGroup string `mapstructure:"required_group"` // Required group for authorization
}

// LDAPConfig holds LDAP authentication configuration
type LDAPConfig struct {
	Server        string `mapstructure:"server"`
	Timeout       int    `mapstructure:"timeout"`
	BindDN        string `mapstructure:"bind_dn"`
	BindPassword  string `mapstructure:"bind_password"`
	UserBaseDN    string `mapstructure:"user_base_dn"`
	UserFilter    string `mapstructure:"user_filter"`
	GroupBaseDN   string `mapstructure:"group_base_dn"`
	GroupFilter   string `mapstructure:"group_filter"`
	RequiredGroup string `mapstructure:"required_group"`
}

// LoggingConfig holds logging configuration
type LoggingConfig struct {
	Level  string `mapstructure:"level"`  // debug | info | warn | error
	Format string `mapstructure:"format"` // json | text
}

// Load loads configuration from environment variables and defaults
// CLI flags take precedence and are bound via viper in the CLI layer
func Load() (*Config, error) {
	v := viper.New()

	// Set defaults
	v.SetDefault("server.port", 8080)
	v.SetDefault("server.host", "0.0.0.0")
	v.SetDefault("storage.uri", "file://./data/registry.json")
	v.SetDefault("storage.token", "")
	v.SetDefault("auth.type", "none")
	v.SetDefault("auth.users_file", "./users.yaml")
	v.SetDefault("auth.ldap.server", "")
	v.SetDefault("auth.ldap.timeout", 30)
	v.SetDefault("auth.ldap.bind_dn", "")
	v.SetDefault("auth.ldap.bind_password", "")
	v.SetDefault("auth.ldap.user_base_dn", "")
	v.SetDefault("auth.ldap.user_filter", "(uid=%s)")
	v.SetDefault("auth.ldap.group_base_dn", "")
	v.SetDefault("auth.ldap.group_filter", "(member=%s)")
	v.SetDefault("auth.ldap.required_group", "")
	v.SetDefault("logging.level", "info")
	v.SetDefault("logging.format", "json")
	v.SetDefault("admins", "")
	v.SetDefault("require_maintainers", false)
	v.SetDefault("trusted_proxies", "")

	// Bind environment variables with prefix derived from branding (e.g., COLA_REGISTRY_)
	v.SetEnvPrefix(branding.EnvPrefix())
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// Unmarshal into config struct
	var cfg Config
	err := v.Unmarshal(&cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	cfg.Admins = principal.ParseList(v.GetString("admins"))
	cfg.TrustedProxies, err = ParseTrustedProxies(v.GetString("trusted_proxies"))
	if err != nil {
		return nil, err
	}

	return &cfg, nil
}

// LoadWithViper loads configuration using a pre-configured viper instance
// This allows CLI flags to be bound before loading
func LoadWithViper(v *viper.Viper) (*Config, error) {
	// Unmarshal into config struct
	var cfg Config
	err := v.Unmarshal(&cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	cfg.Admins = principal.ParseList(v.GetString("admins"))
	cfg.TrustedProxies, err = ParseTrustedProxies(v.GetString("trusted_proxies"))
	if err != nil {
		return nil, err
	}

	return &cfg, nil
}

// NewViper creates a new viper instance with defaults and environment binding
func NewViper() *viper.Viper {
	v := viper.New()

	// Set defaults
	v.SetDefault("server.port", 8080)
	v.SetDefault("server.host", "0.0.0.0")
	v.SetDefault("storage.uri", "file://./data/registry.json")
	v.SetDefault("storage.token", "")
	v.SetDefault("auth.type", "none")
	v.SetDefault("auth.users_file", "./users.yaml")
	v.SetDefault("auth.ldap.server", "")
	v.SetDefault("auth.ldap.bind_dn", "")
	v.SetDefault("auth.ldap.bind_password", "")
	v.SetDefault("auth.ldap.user_base_dn", "")
	v.SetDefault("auth.ldap.user_filter", "(uid=%s)")
	v.SetDefault("auth.ldap.group_base_dn", "")
	v.SetDefault("auth.ldap.group_filter", "(member=%s)")
	v.SetDefault("auth.ldap.required_group", "")
	v.SetDefault("logging.level", "info")
	v.SetDefault("logging.format", "json")
	v.SetDefault("admins", "")
	v.SetDefault("require_maintainers", false)
	v.SetDefault("trusted_proxies", "")

	// Bind environment variables with prefix derived from branding (e.g., COLA_REGISTRY_)
	v.SetEnvPrefix(branding.EnvPrefix())
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	return v
}

// Validate validates the configuration
func (c *Config) Validate() error {
	// Validate server config
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port must be between 1 and 65535")
	}

	// Validate storage URI
	_, err := storage.ParseStorageURI(c.Storage.URI)
	if err != nil {
		return fmt.Errorf("invalid storage URI: %w", err)
	}

	// Validate auth type
	validAuthTypes := map[string]bool{"none": true, "basic": true, "ldap": true, "custom_jwt": true}
	if !validAuthTypes[c.Auth.Type] {
		return fmt.Errorf("auth.type must be 'none', 'basic', 'ldap', or 'custom_jwt'")
	}

	// Validate logging level
	validLevels := map[string]bool{"debug": true, "info": true, "warn": true, "error": true}
	if !validLevels[c.Logging.Level] {
		return fmt.Errorf("logging.level must be debug, info, warn, or error")
	}

	// Validate logging format
	if c.Logging.Format != "json" && c.Logging.Format != "text" {
		return fmt.Errorf("logging.format must be json or text")
	}

	return nil
}

// RolesEnforced reports whether the server enforces roles: the server-admin
// list is non-empty and authentication is on (auth type is not "none").
func (c *Config) RolesEnforced() bool {
	return len(c.Admins) > 0 && c.Auth.Type != "none"
}

// ParseTrustedProxies parses the "trusted_proxies" setting: CIDRs or bare
// IPs separated by commas, whitespace, or both. A bare IPv4 address is a /32
// network and a bare IPv6 address a /128. An IPv4-mapped IPv6 address is
// read as its IPv4 address. It returns nil for an empty setting and an
// error naming the first entry that is neither an IP address nor a CIDR.
func ParseTrustedProxies(text string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, entry := range principal.ParseList(text) {
		prefix, err := parseTrustedProxy(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted_proxies entry %q: %w", entry, err)
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}

func parseTrustedProxy(entry string) (netip.Prefix, error) {
	if strings.Contains(entry, "/") {
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("not a CIDR: %w", err)
		}
		if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		return prefix.Masked(), nil
	}
	addr, err := netip.ParseAddr(entry)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("not an IP address or CIDR: %w", err)
	}
	if addr.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("IP address must not have a zone")
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

// GetParsedStorageURI returns the parsed storage URI
func (c *Config) GetParsedStorageURI() (*storage.StorageURI, error) {
	return storage.ParseStorageURI(c.Storage.URI)
}

// MaskToken returns a masked version of the storage token for logging
func (c *Config) MaskToken() string {
	if c.Storage.Token == "" {
		return ""
	}
	return "***"
}
