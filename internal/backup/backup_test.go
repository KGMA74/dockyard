package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dockyard/internal/store"

	"github.com/minio/minio-go/v7"
)

func TestBackupAndRestore(t *testing.T) {
	endpoint := os.Getenv("DOCKYARD_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("DOCKYARD_TEST_S3_ENDPOINT not set")
	}
	ctx := context.Background()
	cfg := Config{
		Endpoint: endpoint, AccessKey: os.Getenv("DOCKYARD_TEST_S3_ACCESS_KEY"), SecretKey: os.Getenv("DOCKYARD_TEST_S3_SECRET_KEY"),
		Bucket: fmt.Sprintf("dockyard-backup-%d", time.Now().UnixNano()), Region: "us-east-1", Prefix: "backups/", Keep: 2,
	}
	client, err := cfg.connect()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.MakeBucket(ctx, cfg.Bucket, minio.MakeBucketOptions{Region: cfg.Region}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "dockyard.db")
	if _, err := Restore(ctx, cfg, "latest", path); !errors.Is(err, ErrNone) {
		t.Fatalf("restore from an empty bucket: %v", err)
	}
	put := func(name string) {
		t.Helper()
		if _, err := client.PutObject(ctx, cfg.Bucket, cfg.Prefix+name, nil, 0, minio.PutObjectOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	put("someone-elses-file.txt")
	put("dockyard-20200101T000000Z.db.gz")
	put("dockyard-20200102T000000Z.db.gz")

	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateTagRule("saved/*", "v*"); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, db, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	made, err := s.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := list(ctx, client, cfg)
	if err != nil || len(kept) != 2 || kept[0].Name != made.Name || kept[1].Name != "dockyard-20200102T000000Z.db.gz" {
		t.Fatalf("kept = %+v, %v", kept, err)
	}
	if _, err := client.StatObject(ctx, cfg.Bucket, cfg.Prefix+"someone-elses-file.txt", minio.StatObjectOptions{}); err != nil {
		t.Errorf("a file that is not a backup was removed: %v", err)
	}

	// A change made after the backup, still in the write-ahead log.
	if _, err := db.CreateTagRule("later/*", "v*"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err := Restore(ctx, cfg, "dockyard-20200102T000000Z.db.gz", path); err == nil {
		t.Error("an empty backup was restored")
	}
	if _, err := Restore(ctx, cfg, "latest", path); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rules, err := db.ListTagRules()
	if err != nil || len(rules) != 1 || rules[0].RepoPattern != "saved/*" {
		t.Errorf("rules after restore = %+v, %v", rules, err)
	}
	if aside, _ := filepath.Glob(path + ".before-restore-*"); len(aside) == 0 {
		t.Error("the replaced database was not kept")
	}
}
