package easybackups

import (
	"errors"
	"fmt"
	"time"

	"go.laravel.com/config"
)

type Config struct {
	TempPath   string
	PrefixEnv  bool
	Password   string
	JobTimeout time.Duration
	Database   DatabaseConfig
	Files      StorageConfig
}

type StorageConfig struct {
	LocalDisk  string
	LocalPath  string
	RemoteDisk string
	RemotePath string
}

type DatabaseConfig struct {
	StorageConfig
	ExcludeTables    []string
	ExcludeTableData []string
}

func configFromEnv(env *config.Env) Config {
	return Config{
		TempPath:   env.String("EASY_BACKUPS_TEMP_PATH", "easy-backups/tmp"),
		PrefixEnv:  env.Bool("EASY_BACKUPS_PREFIX_ENV", true),
		Password:   env.String("EASY_BACKUPS_PASSWORD", ""),
		JobTimeout: env.Value("EASY_BACKUPS_JOB_TIMEOUT", 2*time.Hour, time.ParseDuration),
		Database: DatabaseConfig{
			StorageConfig:    storageFromEnv(env, "EASY_BACKUPS_DB", "easy-backups/database", "db-backups"),
			ExcludeTables:    env.List("EASY_BACKUPS_DB_EXCLUDE_TABLES"),
			ExcludeTableData: env.List("EASY_BACKUPS_DB_EXCLUDE_TABLE_DATA"),
		},
		Files: storageFromEnv(env, "EASY_BACKUPS_FILES", "easy-backups/files", "file-backups"),
	}
}

func storageFromEnv(env *config.Env, prefix, localPath, remotePath string) StorageConfig {
	return StorageConfig{
		LocalDisk:  env.String(prefix+"_LOCAL_DISK", "local"),
		LocalPath:  env.String(prefix+"_LOCAL_PATH", localPath),
		RemoteDisk: env.String(prefix+"_REMOTE_DISK", "backup"),
		RemotePath: env.String(prefix+"_REMOTE_PATH", remotePath),
	}
}

func (c Config) validate() error {
	if c.TempPath == "" {
		return errors.New("easy-backups: the temporary path can't be empty")
	}
	if c.JobTimeout < time.Second {
		return errors.New("easy-backups: the timeout for queued backups has to be at least a second")
	}
	for kind, storage := range map[string]StorageConfig{"databases": c.Database.StorageConfig, "files": c.Files} {
		if storage.LocalDisk == "" || storage.LocalPath == "" {
			return fmt.Errorf("easy-backups: the local disk and path for %s can't be empty", kind)
		}
	}

	return nil
}
