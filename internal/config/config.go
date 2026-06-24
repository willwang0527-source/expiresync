package config

// Config is the top-level configuration structure.
type Config struct {
	Storage     StorageConfig     `yaml:"storage"`
	Scan        ScanConfig        `yaml:"scan"`
	Directories []DirectoryConfig `yaml:"directories"`
	Logging     LoggingConfig     `yaml:"logging"`
}

// StorageConfig holds the backend type, credentials, and endpoint information.
// Supported types: "tos" (Volcengine TOS), "s3" (AWS S3 compatible: Ceph, MinIO, Aliyun OSS).
type StorageConfig struct {
	// Type selects the backend: "tos" or "s3".
	Type string `yaml:"type"`

	// Endpoint is the service endpoint URL.
	// TOS example: "tos-cn-beijing.volces.com"
	// S3/Ceph example: "http://ceph-rgw.local:7480"
	// Aliyun OSS (S3 mode): "oss-cn-hangzhou.aliyuncs.com"
	Endpoint string `yaml:"endpoint"`

	// Region identifier.
	Region string `yaml:"region"`

	// AccessKey is the access key ID.
	AccessKey string `yaml:"access_key"`

	// SecretKey is the secret access key.
	SecretKey string `yaml:"secret_key"`

	// Bucket is the target bucket name.
	Bucket string `yaml:"bucket"`

	// PathStyle enables path-style addressing (required by Ceph RGW, MinIO).
	// When false (default), virtual-hosted style is used.
	// Only applies to type "s3".
	PathStyle bool `yaml:"path_style"`
}

// ScanConfig holds global scheduling and concurrency settings.
type ScanConfig struct {
	// Schedule accepts a cron expression (e.g. "0 2 * * *") or a robfig/cron
	// duration shorthand (e.g. "@every 1h").
	Schedule string `yaml:"schedule"`

	// ScanConcurrency is the number of goroutines used for directory traversal.
	// Defaults to 8.
	ScanConcurrency int `yaml:"scan_concurrency"`

	// UploadConcurrency is the number of goroutines used for uploads.
	// Defaults to 4.
	UploadConcurrency int `yaml:"upload_concurrency"`

	// QueueSize is the capacity of the bounded channel between scanner and
	// uploader. Defaults to 1000.
	QueueSize int `yaml:"queue_size"`

	// Incremental enables incremental mode: files already backed up (and
	// unmodified since) are skipped.
	Incremental bool `yaml:"incremental"`

	// StateDB is the file path for the SQLite state database.
	// Defaults to "expiresync-state.db" (created in current directory).
	StateDB string `yaml:"state_db"`
}

// DirectoryConfig configures a single watched directory.
type DirectoryConfig struct {
	// Path is the absolute path of the directory on the vePFS mount point.
	Path string `yaml:"path"`

	// ExpireDays is the number of days after last modification before a file
	// is considered expired.
	ExpireDays int `yaml:"expire_days"`

	// TimeField selects which timestamp to use for expiry: "mtime" (default),
	// "atime" (last access), or "ctime" (last metadata change).
	TimeField string `yaml:"time_field"`

	// DeleteAfterBackup controls whether the source file is removed after a
	// successful upload.
	DeleteAfterBackup bool `yaml:"delete_after_backup"`

	// Prefix is the key prefix used in the object storage bucket.
	// If empty, the original file path (without leading slash) is used.
	Prefix string `yaml:"prefix"`

	// MaxDepth limits directory recursion depth. 0 means unlimited.
	MaxDepth int `yaml:"max_depth"`

	// ExcludeFiles is a list of glob patterns matched against file names.
	// Matched files are skipped.
	ExcludeFiles []string `yaml:"exclude_files"`

	// ExcludeDirs is a list of glob patterns matched against directory names.
	// Matched directories are not entered.
	ExcludeDirs []string `yaml:"exclude_dirs"`
}

// LoggingConfig controls log output behaviour.
type LoggingConfig struct {
	// Level is one of: debug, info, warn, error. Defaults to "info".
	Level string `yaml:"level"`

	// Output is "stdout" or an absolute file path. Defaults to "stdout".
	Output string `yaml:"output"`

	// Format is "json" or "text". Defaults to "json".
	Format string `yaml:"format"`
}

// defaults fills in zero-value fields with sensible defaults.
func (c *Config) defaults() {
	if c.Storage.Type == "" {
		c.Storage.Type = "tos"
	}
	if c.Scan.ScanConcurrency <= 0 {
		c.Scan.ScanConcurrency = 8
	}
	if c.Scan.UploadConcurrency <= 0 {
		c.Scan.UploadConcurrency = 4
	}
	if c.Scan.QueueSize <= 0 {
		c.Scan.QueueSize = 1000
	}
	if c.Scan.StateDB == "" {
		c.Scan.StateDB = "expiresync-state.db"
	}
	if c.Logging.Level == "" {
		c.Logging.Level = "info"
	}
	if c.Logging.Output == "" {
		c.Logging.Output = "stdout"
	}
	if c.Logging.Format == "" {
		c.Logging.Format = "json"
	}
}
