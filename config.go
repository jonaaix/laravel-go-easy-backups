package easybackups

import (
	"errors"

	"go.laravel.com/config"
)

type Config struct {
	TempPath  string
	PrefixEnv bool
	Database  DatabaseConfig
}

type DatabaseConfig struct {
	LocalDisk        string
	LocalPath        string
	RemoteDisk       string
	RemotePath       string
	ExcludeTables    []string
	ExcludeTableData []string
}

func configFromEnv(env *config.Env) Config {
	return Config{
		TempPath:  env.String("EASY_BACKUPS_TEMP_PATH", "easy-backups/tmp"),
		PrefixEnv: env.Bool("EASY_BACKUPS_PREFIX_ENV", true),
		Database: DatabaseConfig{
			LocalDisk:        env.String("EASY_BACKUPS_DB_LOCAL_DISK", "local"),
			LocalPath:        env.String("EASY_BACKUPS_DB_LOCAL_PATH", "easy-backups/database"),
			RemoteDisk:       env.String("EASY_BACKUPS_DB_REMOTE_DISK", "backup"),
			RemotePath:       env.String("EASY_BACKUPS_DB_REMOTE_PATH", "db-backups"),
			ExcludeTables:    env.List("EASY_BACKUPS_DB_EXCLUDE_TABLES"),
			ExcludeTableData: env.List("EASY_BACKUPS_DB_EXCLUDE_TABLE_DATA"),
		},
	}
}

func (c Config) validate() error {
	switch {
	case c.TempPath == "":
		return errors.New("easy-backups: the temporary path can't be empty")
	case c.Database.LocalDisk == "" || c.Database.LocalPath == "":
		return errors.New("easy-backups: the local disk and path for databases can't be empty")
	}

	return nil
}
