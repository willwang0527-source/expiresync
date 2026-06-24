package config

import (
	"os"
	"path/filepath"
	"testing"
)

// writeTemp writes content to a temp file and returns its path.
func writeTemp(t *testing.T, content string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "config-*.yaml")
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}
	if _, err := f.WriteString(content); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	f.Close()
	return f.Name()
}

const validYAML = `
storage:
  type: "tos"
  endpoint: "tos-cn-beijing.volces.com"
  region: "cn-beijing"
  access_key: "AK123"
  secret_key: "SK456"
  bucket: "my-bucket"
scan:
  schedule: "0 2 * * *"
  scan_concurrency: 4
  upload_concurrency: 2
  queue_size: 500
  incremental: true
  state_db: "/tmp/state.db"
directories:
  - path: "/mnt/vepfs/logs"
    expire_days: 30
    delete_after_backup: true
    prefix: "backup/logs"
logging:
  level: "info"
  output: "stdout"
  format: "json"
`

func TestLoad_ValidConfig(t *testing.T) {
	path := writeTemp(t, validYAML)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.Storage.Endpoint != "tos-cn-beijing.volces.com" {
		t.Errorf("endpoint = %q, want %q", cfg.Storage.Endpoint, "tos-cn-beijing.volces.com")
	}
	if cfg.Storage.Bucket != "my-bucket" {
		t.Errorf("bucket = %q, want %q", cfg.Storage.Bucket, "my-bucket")
	}
	if cfg.Storage.Type != "tos" {
		t.Errorf("type = %q, want %q", cfg.Storage.Type, "tos")
	}
	if cfg.Scan.ScanConcurrency != 4 {
		t.Errorf("scan_concurrency = %d, want 4", cfg.Scan.ScanConcurrency)
	}
	if len(cfg.Directories) != 1 {
		t.Fatalf("directories len = %d, want 1", len(cfg.Directories))
	}
	if cfg.Directories[0].ExpireDays != 30 {
		t.Errorf("expire_days = %d, want 30", cfg.Directories[0].ExpireDays)
	}
}

func TestLoad_S3Config(t *testing.T) {
	yaml := `
storage:
  type: "s3"
  endpoint: "http://ceph-rgw.local:7480"
  region: "us-east-1"
  access_key: "AK"
  secret_key: "SK"
  bucket: "backup"
  path_style: true
scan:
  schedule: "@daily"
directories:
  - path: "/mnt/data"
    expire_days: 7
`
	path := writeTemp(t, yaml)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Storage.Type != "s3" {
		t.Errorf("type = %q, want s3", cfg.Storage.Type)
	}
	if !cfg.Storage.PathStyle {
		t.Error("path_style should be true for Ceph")
	}
}

func TestLoad_EnvVarExpansion(t *testing.T) {
	t.Setenv("TEST_AK", "expanded-ak")
	t.Setenv("TEST_SK", "expanded-sk")

	yaml := `
storage:
  type: "tos"
  endpoint: "tos-cn-beijing.volces.com"
  region: "cn-beijing"
  access_key: "${TEST_AK}"
  secret_key: "${TEST_SK}"
  bucket: "bucket"
scan:
  schedule: "@daily"
directories:
  - path: "/mnt/data"
    expire_days: 7
`
	path := writeTemp(t, yaml)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Storage.AccessKey != "expanded-ak" {
		t.Errorf("access_key = %q, want %q", cfg.Storage.AccessKey, "expanded-ak")
	}
	if cfg.Storage.SecretKey != "expanded-sk" {
		t.Errorf("secret_key = %q, want %q", cfg.Storage.SecretKey, "expanded-sk")
	}
}

func TestLoad_Defaults(t *testing.T) {
	yaml := `
storage:
  endpoint: "tos-cn-beijing.volces.com"
  region: "cn-beijing"
  access_key: "ak"
  secret_key: "sk"
  bucket: "b"
scan:
  schedule: "@daily"
directories:
  - path: "/mnt/data"
    expire_days: 7
`
	path := writeTemp(t, yaml)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Defaults applied
	if cfg.Storage.Type != "tos" {
		t.Errorf("default storage.type = %q, want tos", cfg.Storage.Type)
	}
	if cfg.Scan.ScanConcurrency != 8 {
		t.Errorf("default scan_concurrency = %d, want 8", cfg.Scan.ScanConcurrency)
	}
	if cfg.Scan.UploadConcurrency != 4 {
		t.Errorf("default upload_concurrency = %d, want 4", cfg.Scan.UploadConcurrency)
	}
	if cfg.Scan.QueueSize != 1000 {
		t.Errorf("default queue_size = %d, want 1000", cfg.Scan.QueueSize)
	}
	if cfg.Logging.Level != "info" {
		t.Errorf("default logging.level = %q, want info", cfg.Logging.Level)
	}
	if cfg.Logging.Format != "json" {
		t.Errorf("default logging.format = %q, want json", cfg.Logging.Format)
	}
}

func TestLoad_MissingRequiredFields(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "missing endpoint",
			yaml: `
storage:
  type: "tos"
  region: "cn-beijing"
  access_key: "ak"
  secret_key: "sk"
  bucket: "b"
scan:
  schedule: "@daily"
directories:
  - path: "/mnt/data"
    expire_days: 7
`,
		},
		{
			name: "missing schedule",
			yaml: `
storage:
  type: "tos"
  endpoint: "ep"
  region: "r"
  access_key: "ak"
  secret_key: "sk"
  bucket: "b"
directories:
  - path: "/mnt/data"
    expire_days: 7
`,
		},
		{
			name: "no directories",
			yaml: `
storage:
  type: "tos"
  endpoint: "ep"
  region: "r"
  access_key: "ak"
  secret_key: "sk"
  bucket: "b"
scan:
  schedule: "@daily"
`,
		},
		{
			name: "expire_days zero",
			yaml: `
storage:
  type: "tos"
  endpoint: "ep"
  region: "r"
  access_key: "ak"
  secret_key: "sk"
  bucket: "b"
scan:
  schedule: "@daily"
directories:
  - path: "/mnt/data"
    expire_days: 0
`,
		},
		{
			name: "invalid type",
			yaml: `
storage:
  type: "azure"
  endpoint: "ep"
  region: "r"
  access_key: "ak"
  secret_key: "sk"
  bucket: "b"
scan:
  schedule: "@daily"
directories:
  - path: "/mnt/data"
    expire_days: 7
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTemp(t, tc.yaml)
			_, err := Load(path)
			if err == nil {
				t.Error("expected error, got nil")
			}
		})
	}
}

func TestLoad_FileNotFound(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nonexistent.yaml"))
	if err == nil {
		t.Error("expected error for missing file, got nil")
	}
}

func TestExpandEnvVars(t *testing.T) {
	t.Setenv("MY_VAR", "hello")
	t.Setenv("EMPTY_VAR", "")

	cases := []struct {
		input string
		want  string
	}{
		{"${MY_VAR}", "hello"},
		{"prefix_${MY_VAR}_suffix", "prefix_hello_suffix"},
		{"${EMPTY_VAR}", ""},
		{"${UNDEFINED_VAR_XYZ}", ""},
		{"no variables here", "no variables here"},
		{"${MY_VAR}${MY_VAR}", "hellohello"},
	}

	for _, tc := range cases {
		got := expandEnvVars(tc.input)
		if got != tc.want {
			t.Errorf("expandEnvVars(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}
