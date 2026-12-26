package store

import "strings"

type AuditEntry struct {
	ID       int64  `json:"id"`
	At       string `json:"at"`
	Actor    string `json:"actor"`
	Action   string `json:"action"`
	Repo     string `json:"repo,omitempty"`
	Tag      string `json:"tag,omitempty"`
	SourceIP string `json:"source_ip,omitempty"`
	Result   string `json:"result"`
	Details  string `json:"details,omitempty"`
}

func (s *Store) AddAudit(e AuditEntry) error {
	_, err := s.db.Exec(
		`INSERT INTO audit_log (actor, action, repo, tag, source_ip, result, details)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.Actor, e.Action, e.Repo, e.Tag, e.SourceIP, e.Result, e.Details,
	)
	return err
}

// AuditFilter narrows the journal; its zero value matches everything.
type AuditFilter struct {
	Repo  string // exact name
	Actor string // exact name
	// Query is part of an account, an address, or a repository[:tag] as
	// stored or as its build tool writes it (group:artifact, @scope/name).
	Query string
	// Failed keeps what was refused or went wrong.
	Failed bool
}

// auditSeparators makes "bf.kgmadev:lib", "bf/kgmadev/lib" and "@scope/lib"
// comparable: every separator of a name becomes a dot.
var auditSeparators = strings.NewReplacer("/", ".", ":", ".", "@", ".")

// ListAudit returns the entries matching filter, newest first, plus their
// total count.
func (s *Store) ListAudit(filter AuditFilter, limit, offset int) ([]*AuditEntry, int, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	where := " WHERE 1=1"
	args := []any{}
	if filter.Repo != "" {
		where += " AND repo = ?"
		args = append(args, filter.Repo)
	}
	if filter.Actor != "" {
		where += " AND actor = ?"
		args = append(args, filter.Actor)
	}
	if q := strings.ToLower(strings.TrimSpace(filter.Query)); q != "" {
		where += ` AND (instr(lower(actor), ?) OR instr(source_ip, ?) OR instr(lower(details), ?)
			OR instr(replace(replace('.' || lower(repo) || ':' || lower(tag), '/', '.'), ':', '.'), ?))`
		args = append(args, q, q, q, auditSeparators.Replace(q))
	}
	if filter.Failed {
		where += " AND (result = 'failure' OR result GLOB '[45][0-9][0-9]')"
	}

	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM audit_log`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.Query(
		`SELECT id, at, actor, action, repo, tag, source_ip, result, details
		 FROM audit_log`+where+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...,
	)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	var entries []*AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Repo, &e.Tag,
			&e.SourceIP, &e.Result, &e.Details); err != nil {
			return nil, 0, err
		}
		entries = append(entries, &e)
	}
	return entries, total, rows.Err()
}
