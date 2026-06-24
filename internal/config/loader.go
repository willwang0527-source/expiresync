package config

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// envVarPattern matches ${VAR_NAME} placeholders in config values.
var envVarPattern = regexp.MustCompile(`\$\{([^}]+)\}`)

// Load reads the YAML file at path, expands ${ENV_VAR} placeholders, applies
// defaults, and validates the resulting Config.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read file %q: %w", path, err)
	}

	expanded := expandEnvVars(string(raw))

	var cfg Config
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return nil, fmt.Errorf("config: parse YAML: %w", err)
	}

	cfg.defaults()

	if err := validate(&cfg); err != nil {
		return nil, fmt.Errorf("config: validation failed: %w", err)
	}

	return &cfg, nil
}

// expandEnvVars replaces every ${VAR} occurrence with the value of the
// corresponding environment variable. Unknown variables are replaced with an
// empty string.
func expandEnvVars(s string) string {
	return envVarPattern.ReplaceAllStringFunc(s, func(match string) string {
		// Extract the variable name from ${NAME}
		name := match[2 : len(match)-1]
		return os.Getenv(name)
	})
}

// validate checks that required fields are present and values are sensible.
func validate(cfg *Config) error {
	var errs []string

	// Storage
	switch strings.ToLower(cfg.Storage.Type) {
	case "tos", "s3":
		// valid
	default:
		errs = append(errs, fmt.Sprintf("storage.type %q is invalid (must be tos or s3)", cfg.Storage.Type))
	}
	if cfg.Storage.Endpoint == "" {
		errs = append(errs, "storage.endpoint is required")
	}
	if cfg.Storage.Region == "" {
		errs = append(errs, "storage.region is required")
	}
	if cfg.Storage.AccessKey == "" {
		errs = append(errs, "storage.access_key is required")
	}
	if cfg.Storage.SecretKey == "" {
		errs = append(errs, "storage.secret_key is required")
	}
	if cfg.Storage.Bucket == "" {
		errs = append(errs, "storage.bucket is required")
	}

	// Scan
	if cfg.Scan.Schedule == "" {
		errs = append(errs, "scan.schedule is required")
	}

	// Directories
	if len(cfg.Directories) == 0 {
		errs = append(errs, "at least one directory must be configured")
	}
	for i, d := range cfg.Directories {
		if d.Path == "" {
			errs = append(errs, fmt.Sprintf("directories[%d].path is required", i))
		}
		if d.ExpireDays <= 0 {
			errs = append(errs, fmt.Sprintf("directories[%d].expire_days must be > 0", i))
		}
		if d.TimeField != "" {
			switch strings.ToLower(d.TimeField) {
			case "mtime", "atime", "ctime":
				// valid
			default:
				errs = append(errs, fmt.Sprintf("directories[%d].time_field %q is invalid (must be mtime, atime, or ctime)", i, d.TimeField))
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}
