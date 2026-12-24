package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"dockyard/config"
	"dockyard/internal/backup"
)

const backupTimeout = 30 * time.Minute

func databasePath(cfg *config.Config) string { return filepath.Join(cfg.StoragePath, "dockyard.db") }

// BackupConfig reads where backups go from the settings.
func BackupConfig(cfg *config.Config) backup.Config {
	return backup.Config{
		Endpoint: cfg.BackupS3Endpoint, AccessKey: cfg.BackupS3AccessKey, SecretKey: cfg.BackupS3SecretKey,
		Bucket: cfg.BackupS3Bucket, Region: cfg.BackupS3Region, Secure: cfg.BackupS3Secure,
		Prefix: cfg.BackupS3Prefix, Keep: cfg.BackupKeep,
	}
}

// restoreIfEmpty starts from the latest backup when the volume has no
// database. A backup that exists but cannot be read is an error: starting
// empty would look like a fresh install, and tonight's backup would be of it.
func restoreIfEmpty(cfg *config.Config) error {
	path := databasePath(cfg)
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), backupTimeout)
	defer cancel()
	b, err := backup.Restore(ctx, BackupConfig(cfg), "latest", path)
	if errors.Is(err, backup.ErrNone) {
		slog.Info("backup: no database and no backup, starting fresh")
		return nil
	}
	if err == nil {
		slog.Warn("backup: no database on the volume, restored the latest backup", "backup", b.Name)
	}
	return err
}

// RestoreCommand is "dockyard restore-backup [name]". The server must be
// stopped.
func RestoreCommand(cfg *config.Config, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), backupTimeout)
	defer cancel()
	b, err := backup.Restore(ctx, BackupConfig(cfg), name, databasePath(cfg))
	if err != nil {
		return err
	}
	slog.Info("backup: restored, start the server again", "backup", b.Name, "database", databasePath(cfg))
	return nil
}

func (s *Server) runBackup() {
	if s.backups == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), backupTimeout)
	defer cancel()
	b, err := s.backups.Run(ctx)
	if err != nil {
		slog.Error("backup: failed", "err", err)
		return
	}
	slog.Info("backup: done", "backup", b.Name, "size", gcHumanSize(b.Size))
}
