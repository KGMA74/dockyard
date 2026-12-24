package store

import (
	"strings"
	"time"
)

// History that nothing else deletes: scans outlive the images they describe,
// and the webhook and replication outboxes keep every delivery.

// ScannedImage is one image digest that has scans, with one repository it
// was scanned in.
type ScannedImage struct {
	Name   string
	Digest string
}

// ScannedImages lists the images whose last scan is older than cutoff.
func (s *Store) ScannedImages(cutoff time.Time) ([]ScannedImage, error) {
	// Grouped by digest: a digest scanned after the cutoff is left out whole,
	// its image may still be on its way in.
	rows, err := s.db.Query(`SELECT MAX(name), digest FROM scans GROUP BY digest HAVING MAX(created_at) < ?`, sqliteTime(cutoff))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ScannedImage
	for rows.Next() {
		var i ScannedImage
		if err := rows.Scan(&i.Name, &i.Digest); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// DeleteScansOfDigests removes every finished scan of these images, with
// their reports and vulnerabilities.
func (s *Store) DeleteScansOfDigests(digests []string) (int64, error) {
	var total int64
	for len(digests) > 0 {
		batch := digests[:min(len(digests), 200)]
		digests = digests[len(batch):]
		args := make([]any, len(batch))
		for i, d := range batch {
			args[i] = d
		}
		res, err := s.db.Exec(`DELETE FROM scans WHERE status IN ('succeeded', 'failed') AND digest IN (?`+
			strings.Repeat(", ?", len(batch)-1)+`)`, args...)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

// DeleteOldScans removes finished scans older than cutoff, except the latest
// successful scan of each image: the pull gate and the reports rely on it,
// however old it is.
func (s *Store) DeleteOldScans(cutoff time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM scans WHERE status IN ('succeeded', 'failed') AND created_at < ?
		AND id NOT IN (`+latestSuccessfulScans+`)`, sqliteTime(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// FailInterruptedScans closes the scans a stopped server left "running".
func (s *Store) FailInterruptedScans() (int64, error) {
	res, err := s.db.Exec(`UPDATE scans SET status = 'failed', finished_at = ?, error = 'interrupted: the server stopped during the scan'
		WHERE status = 'running'`, nowRFC3339())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteOldDeliveries removes webhook and replication deliveries created
// before cutoff that will never be attempted again: delivered, or given up
// after maxAttempts.
func (s *Store) DeleteOldDeliveries(cutoff time.Time, maxAttempts int) (int64, error) {
	var total int64
	for _, table := range []string{"webhook_deliveries", "replication_deliveries"} {
		res, err := s.db.Exec(`DELETE FROM `+table+` WHERE created_at < ? AND (delivered_at IS NOT NULL OR attempts >= ?)`,
			sqliteTime(cutoff), maxAttempts)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

// sqliteTime formats t like the created_at columns' default, so that the
// text comparison orders them.
func sqliteTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
