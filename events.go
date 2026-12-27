package easybackups

type BackupSucceeded struct {
	Disk  string
	Path  string
	Size  int64
	Paths []string
}

type BackupFailed struct {
	Backup BackupConfig
	Err    error
}

type BackupInvalid struct {
	Disk   string
	Path   string
	Reason string
}

type CleanupSucceeded struct {
	Disk    string
	Path    string
	Deleted int
}

type RestoreSucceeded struct {
	Disk     string
	Path     string
	Database string
}

type RestoreFailed struct {
	Restore RestoreConfig
	Err     error
}
