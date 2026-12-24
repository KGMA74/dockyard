package store

import "errors"

var ErrTagRuleNotFound = errors.New("tag rule not found")

// TagRule makes the tags it matches immutable.
type TagRule struct {
	ID          int64  `json:"id"`
	RepoPattern string `json:"repo_pattern"`
	TagPattern  string `json:"tag_pattern"`
	CreatedAt   string `json:"created_at"`
}

// CreateTagRule adds a rule; adding the same one twice changes nothing.
func (s *Store) CreateTagRule(repoPattern, tagPattern string) (*TagRule, error) {
	if _, err := s.db.Exec(`INSERT INTO tag_rules (repo_pattern, tag_pattern) VALUES (?, ?)
		ON CONFLICT DO NOTHING`, repoPattern, tagPattern); err != nil {
		return nil, err
	}
	var r TagRule
	err := s.db.QueryRow(`SELECT id, repo_pattern, tag_pattern, created_at FROM tag_rules
		WHERE repo_pattern = ? AND tag_pattern = ?`, repoPattern, tagPattern).
		Scan(&r.ID, &r.RepoPattern, &r.TagPattern, &r.CreatedAt)
	return &r, err
}

func (s *Store) ListTagRules() ([]TagRule, error) {
	rows, err := s.db.Query(`SELECT id, repo_pattern, tag_pattern, created_at FROM tag_rules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []TagRule{}
	for rows.Next() {
		var r TagRule
		if err := rows.Scan(&r.ID, &r.RepoPattern, &r.TagPattern, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteTagRule(id int64) error {
	res, err := s.db.Exec(`DELETE FROM tag_rules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTagRuleNotFound
	}
	return nil
}
