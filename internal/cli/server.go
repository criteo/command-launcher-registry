package cli

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/criteo/command-launcher-registry/internal/auth"
	"github.com/criteo/command-launcher-registry/internal/branding"
	"github.com/criteo/command-launcher-registry/internal/config"
	"github.com/criteo/command-launcher-registry/internal/server"
	"github.com/criteo/command-launcher-registry/internal/storage"
)

// Exit codes
const (
	ExitCodeOK                  = 0
	ExitCodeInvalidConfig       = 1
	ExitCodeStorageInitFailed   = 2
	ExitCodeServerStartupFailed = 3
)

// Version information - set from main.go via SetVersionInfo
var (
	version  = "dev"
	buildNum = "local"
)

// SetVersionInfo sets version information from the main package.
func SetVersionInfo(ver, build string) {
	version = ver
	buildNum = build
}

var v *viper.Viper

// ServerCmd represents the server command
var ServerCmd = &cobra.Command{
	Use:   "server",
	Short: "Start the registry HTTP server",
	Long:  `Start the HTTP server that serves Command Launcher registry index and provides REST API for registry management.`,
	RunE:  runServer,
}

// SetupFlags registers all branding-dependent flags on the server command
// and binds them to viper. Must be called after branding.Init() and before
// rootCmd.Execute().
func SetupFlags() {
	v = config.NewViper()

	ev := branding.EnvVar // shorthand

	// CLI flags - these take precedence over environment variables
	// Defaults here match viper defaults so --help shows them; viper uses flag.Changed for precedence.
	ServerCmd.Flags().String("storage-uri", "file://./data/registry.json", fmt.Sprintf("Storage URI (or %s)", ev("STORAGE_URI")))
	ServerCmd.Flags().String("storage-token", "", fmt.Sprintf("Storage authentication token (or %s)", ev("STORAGE_TOKEN")))
	ServerCmd.Flags().Int("port", 8080, fmt.Sprintf("Server port (or %s)", ev("SERVER_PORT")))
	ServerCmd.Flags().String("host", "0.0.0.0", fmt.Sprintf("Bind address (or %s)", ev("SERVER_HOST")))
	ServerCmd.Flags().String("log-level", "info", fmt.Sprintf("Log level: debug|info|warn|error (or %s)", ev("LOGGING_LEVEL")))
	ServerCmd.Flags().String("log-format", "json", fmt.Sprintf("Log format: json|text (or %s)", ev("LOGGING_FORMAT")))
	ServerCmd.Flags().String("auth-type", "none", fmt.Sprintf("Authentication type: none|basic|ldap|custom_jwt (or %s)", ev("AUTH_TYPE")))
	ServerCmd.Flags().String("auth-ldap-server", "", fmt.Sprintf("LDAP server URL, e.g., ldap://ldap.example.com (or %s)", ev("AUTH_LDAP_SERVER")))
	ServerCmd.Flags().Int("auth-ldap-timeout", 30, fmt.Sprintf("LDAP connection timeout in seconds (or %s)", ev("AUTH_LDAP_TIMEOUT")))
	ServerCmd.Flags().String("auth-ldap-bind-dn", "", fmt.Sprintf("LDAP bind DN for service account (or %s)", ev("AUTH_LDAP_BIND_DN")))
	ServerCmd.Flags().String("auth-ldap-user-base-dn", "", fmt.Sprintf("LDAP base DN for user searches (or %s)", ev("AUTH_LDAP_USER_BASE_DN")))
	ServerCmd.Flags().String("auth-custom-jwt-script", "", fmt.Sprintf("Path to JWT validator script (or %s)", ev("AUTH_CUSTOM_JWT_SCRIPT")))
	ServerCmd.Flags().String("auth-custom-jwt-required-group", "", fmt.Sprintf("Required group for authorization (or %s)", ev("AUTH_CUSTOM_JWT_REQUIRED_GROUP")))
	ServerCmd.Flags().Bool("require-maintainers", false, fmt.Sprintf("Reject packages created or updated with no maintainers (or %s)", ev("REQUIRE_MAINTAINERS")))
	ServerCmd.Flags().String("admins", "", fmt.Sprintf("Server admins: users or groups, comma or space separated; a non-empty list turns role enforcement on (or %s)", ev("ADMINS")))
	ServerCmd.Flags().String("trusted-proxies", "", fmt.Sprintf("Reverse proxies trusted to set X-Forwarded-For and X-Real-IP: CIDRs or IPs, comma or space separated; empty ignores those headers (or %s)", ev("TRUSTED_PROXIES")))

	// Bind CLI flags to viper
	v.BindPFlag("storage.uri", ServerCmd.Flags().Lookup("storage-uri"))
	v.BindPFlag("storage.token", ServerCmd.Flags().Lookup("storage-token"))
	v.BindPFlag("server.port", ServerCmd.Flags().Lookup("port"))
	v.BindPFlag("server.host", ServerCmd.Flags().Lookup("host"))
	v.BindPFlag("logging.level", ServerCmd.Flags().Lookup("log-level"))
	v.BindPFlag("logging.format", ServerCmd.Flags().Lookup("log-format"))
	v.BindPFlag("auth.type", ServerCmd.Flags().Lookup("auth-type"))
	v.BindPFlag("auth.ldap.server", ServerCmd.Flags().Lookup("auth-ldap-server"))
	v.BindPFlag("auth.ldap.timeout", ServerCmd.Flags().Lookup("auth-ldap-timeout"))
	v.BindPFlag("auth.ldap.bind_dn", ServerCmd.Flags().Lookup("auth-ldap-bind-dn"))
	v.BindPFlag("auth.ldap.user_base_dn", ServerCmd.Flags().Lookup("auth-ldap-user-base-dn"))
	v.BindPFlag("auth.custom_jwt.script", ServerCmd.Flags().Lookup("auth-custom-jwt-script"))
	v.BindPFlag("auth.custom_jwt.required_group", ServerCmd.Flags().Lookup("auth-custom-jwt-required-group"))
	v.BindPFlag("admins", ServerCmd.Flags().Lookup("admins"))
	v.BindPFlag("require_maintainers", ServerCmd.Flags().Lookup("require-maintainers"))
	v.BindPFlag("trusted_proxies", ServerCmd.Flags().Lookup("trusted-proxies"))
}

func runServer(cmd *cobra.Command, args []string) error {
	// Load configuration (CLI flags > env vars > defaults)
	cfg, err := config.LoadWithViper(v)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load configuration: %v\n", err)
		os.Exit(ExitCodeInvalidConfig)
	}

	// Validate configuration
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: invalid configuration: %v\n", err)
		os.Exit(ExitCodeInvalidConfig)
	}

	// Create loggers: the audit logger ignores the log level, so write
	// audit lines are always visible.
	logger := server.NewLogger(os.Stdout, cfg.Logging.Level, cfg.Logging.Format)
	auditLogger := server.NewAuditLogger(os.Stdout, cfg.Logging.Format)

	// Log effective configuration at startup (with masked token)
	logEffectiveConfig(cfg, logger)
	logRoleSettings(cfg, logger)
	logRequireMaintainers(cfg, logger)
	logTrustedProxies(cfg, logger)

	// Parse storage URI
	storageURI, err := cfg.GetParsedStorageURI()
	if err != nil {
		logger.Error("Failed to parse storage URI",
			"error", err,
			"storage_uri", cfg.Storage.URI)
		os.Exit(ExitCodeInvalidConfig)
	}

	// Initialize storage using factory
	store, err := storage.NewStorage(storageURI, cfg.Storage.Token, logger)
	if err != nil {
		logger.Error("Failed to initialize storage",
			"error", err,
			"storage_uri", cfg.Storage.URI,
			"scheme", storageURI.Scheme)
		os.Exit(ExitCodeStorageInitFailed)
	}

	// Initialize authenticator
	var authenticator auth.Authenticator
	switch cfg.Auth.Type {
	case "none":
		authenticator = auth.NewNoAuth()
		logger.Info("Authentication disabled (auth.type=none)")
	case "basic":
		authenticator, err = auth.NewBasicAuth(cfg.Auth.UsersFile, logger)
		if err != nil {
			logger.Error("Failed to initialize basic auth",
				"error", err,
				"users_file", cfg.Auth.UsersFile)
			os.Exit(ExitCodeStorageInitFailed)
		}
	case "ldap":
		authenticator, err = auth.NewLDAPAuth(cfg.Auth.LDAP, logger)
		if err != nil {
			logger.Error("Failed to initialize LDAP auth",
				"error", err,
				"server", cfg.Auth.LDAP.Server)
			os.Exit(ExitCodeStorageInitFailed)
		}
		logger.Info("LDAP authentication enabled",
			"server", cfg.Auth.LDAP.Server,
			"user_base_dn", cfg.Auth.LDAP.UserBaseDN)
	case "custom_jwt":
		authenticator, err = auth.NewCustomJWTAuth(cfg.Auth.CustomJWT, logger)
		if err != nil {
			logger.Error("Failed to initialize custom JWT auth",
				"error", err)
			os.Exit(ExitCodeStorageInitFailed)
		}
		logger.Info("Custom JWT authentication enabled")
	default:
		logger.Error("Unsupported auth type", "auth_type", cfg.Auth.Type)
		os.Exit(ExitCodeInvalidConfig)
	}

	// Create server
	srv := server.NewServer(cfg, logger, auditLogger, store, authenticator)

	// Start server
	logger.Info("Server ready to accept connections",
		"address", fmt.Sprintf("http://%s:%d", cfg.Server.Host, cfg.Server.Port))

	if err := srv.Start(); err != nil {
		logger.Error("Server stopped with error", "error", err)
		os.Exit(ExitCodeServerStartupFailed)
	}

	return nil
}

// logEffectiveConfig logs the effective configuration at startup
func logEffectiveConfig(cfg *config.Config, logger *slog.Logger) {
	tokenDisplay := cfg.MaskToken()
	if tokenDisplay == "" {
		tokenDisplay = "(not set)"
	}

	// Format version string
	versionStr := version
	if buildNum != "" && buildNum != "local" {
		versionStr = fmt.Sprintf("%s (build %s)", version, buildNum)
	}

	logger.Info("Server starting with configuration",
		"version", versionStr,
		"storage_uri", cfg.Storage.URI,
		"storage_token", tokenDisplay,
		"port", cfg.Server.Port,
		"host", cfg.Server.Host,
		"log_level", cfg.Logging.Level,
		"log_format", cfg.Logging.Format,
		"auth_type", cfg.Auth.Type,
		"auth_users_file", cfg.Auth.UsersFile,
	)
}

// logRoleSettings logs whether role enforcement is on and the server-admin
// list, and warns when the list is set but auth type "none" makes the
// server ignore it.
func logRoleSettings(cfg *config.Config, logger *slog.Logger) {
	admins := cfg.Admins
	if admins == nil {
		admins = []string{}
	}
	msg := "Role enforcement is off"
	if cfg.RolesEnforced() {
		msg = "Role enforcement is on"
	}
	logger.Info(msg,
		"enforced", cfg.RolesEnforced(),
		"server_admins", admins,
		"auth_type", cfg.Auth.Type,
	)
	if len(cfg.Admins) > 0 && cfg.Auth.Type == "none" {
		logger.Warn("Server admins are set but auth.type is none: roles are ignored and every write is allowed",
			"server_admins", admins,
		)
	}
}

// logRequireMaintainers logs whether the required-maintainers rule is on.
func logRequireMaintainers(cfg *config.Config, logger *slog.Logger) {
	msg := "Required maintainers rule is off"
	if cfg.RequireMaintainers {
		msg = "Required maintainers rule is on: new packages and package updates need at least one maintainer"
	}
	logger.Info(msg, "require_maintainers", cfg.RequireMaintainers)
}

// logTrustedProxies logs whether the rate limiter trusts forwarded headers
// and from which networks.
func logTrustedProxies(cfg *config.Config, logger *slog.Logger) {
	proxies := make([]string, 0, len(cfg.TrustedProxies))
	for _, p := range cfg.TrustedProxies {
		proxies = append(proxies, p.String())
	}
	msg := "Forwarded headers are ignored: no trusted proxies, the rate limiter keys on the connection's peer address"
	if len(proxies) > 0 {
		msg = "Forwarded headers are trusted from the trusted proxies: the rate limiter reads X-Forwarded-For and X-Real-IP on their connections"
	}
	logger.Info(msg, "trusted_proxies", proxies)
}
